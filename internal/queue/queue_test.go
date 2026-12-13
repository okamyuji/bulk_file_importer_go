package queue_test

import (
	"context"
	"database/sql"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/okamyuji/bulk_file_importer_go/internal/audit"
	"github.com/okamyuji/bulk_file_importer_go/internal/queue"
	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
	"github.com/okamyuji/bulk_file_importer_go/internal/storetest"
)

// 失敗したテストの原因を追えるよう、ワーカーの記録は標準エラーに出す。
var logTo io.Writer = os.Stderr

func count(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRowContext(context.WithoutCancel(t.Context()), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

func start(t *testing.T, w *queue.Worker) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- w.Run(ctx) }()
	stopped := false
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run() = %v", err)
		}
	}
	t.Cleanup(stop)
	return stop
}

func newWorker(db *sql.DB, handle queue.Handler) *queue.Worker {
	return &queue.Worker{DB: db, Threads: 2, Handle: handle, Log: audit.New(logTo, "info"), ShutdownTimeout: 200 * time.Millisecond}
}

func TestWorkerFinishesEnqueuedJobs(t *testing.T) {
	db, _ := storetest.Open(t)
	var seen atomic.Int64
	w := newWorker(db.Queue, func(_ context.Context, j *queue.Job) error {
		id, err := j.ID()
		seen.Add(id)
		return err
	})
	if err := queue.Enqueue(t.Context(), db.Queue, queue.NewJob("CsvChunkJob", "csv_chunk", 3), queue.NewJob("CsvChunkJob", "csv_chunk", 4)); err != nil {
		t.Fatal(err)
	}
	start(t, w)
	eventually(t, "both jobs to finish", func() bool {
		return count(t, db.Queue, "SELECT COUNT(*) FROM solid_queue_jobs WHERE finished_at IS NOT NULL") == 2
	})
	if seen.Load() != 7 {
		t.Errorf("handled ids sum = %d, want 7", seen.Load())
	}
	if n := count(t, db.Queue, "SELECT (SELECT COUNT(*) FROM solid_queue_ready_executions) + (SELECT COUNT(*) FROM solid_queue_claimed_executions)"); n != 0 {
		t.Errorf("%d executions left", n)
	}
}

func TestEnqueueWithoutJobsDoesNothing(t *testing.T) {
	if err := queue.Enqueue(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
}

func TestWorkerRecordsFailure(t *testing.T) {
	db, _ := storetest.Open(t)
	w := newWorker(db.Queue, func(context.Context, *queue.Job) error {
		return rubycompat.ArgumentErrorf("だめ\xff")
	})
	if err := queue.Enqueue(t.Context(), db.Queue, queue.NewJob("FileImportJob", "file_import", 1)); err != nil {
		t.Fatal(err)
	}
	start(t, w)
	eventually(t, "failure", func() bool { return count(t, db.Queue, "SELECT COUNT(*) FROM solid_queue_failed_executions") == 1 })
	if n := count(t, db.Queue, "SELECT COUNT(*) FROM solid_queue_failed_executions WHERE error->>'$.exception_class' = 'ArgumentError' AND error->>'$.message' LIKE 'だめ%'"); n != 1 {
		t.Error("the error columns do not describe the failure")
	}
	if n := count(t, db.Queue, "SELECT COUNT(*) FROM solid_queue_claimed_executions"); n != 0 {
		t.Errorf("%d claims left", n)
	}
}

func TestWorkerRecordsPanicAsFailure(t *testing.T) {
	db, _ := storetest.Open(t)
	w := newWorker(db.Queue, func(context.Context, *queue.Job) error { panic("boom") })
	if err := queue.Enqueue(t.Context(), db.Queue, queue.NewJob("FileImportJob", "file_import", 1)); err != nil {
		t.Fatal(err)
	}
	start(t, w)
	eventually(t, "failure", func() bool {
		return count(t, db.Queue, "SELECT COUNT(*) FROM solid_queue_failed_executions WHERE error LIKE '%boom%'") == 1
	})
}

func TestRetryRunsAgainAfterDelay(t *testing.T) {
	db, _ := storetest.Open(t)
	var runs atomic.Int64
	w := newWorker(db.Queue, func(_ context.Context, j *queue.Job) error {
		if runs.Add(1) == 1 {
			return j.RetryAfter(500 * time.Millisecond)
		}
		if j.Executions != 2 || j.ProviderJobID == nil {
			t.Errorf("second run: executions = %d, provider job = %v", j.Executions, j.ProviderJobID)
		}
		return nil
	})
	w.DispatchInterval = 50 * time.Millisecond
	if err := queue.Enqueue(t.Context(), db.Queue, queue.NewJob("CsvChunkJob", "csv_chunk", 1)); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	start(t, w)
	eventually(t, "two finished rows", func() bool {
		return count(t, db.Queue, "SELECT COUNT(*) FROM solid_queue_jobs WHERE finished_at IS NOT NULL") == 2
	})
	if elapsed := time.Since(began); elapsed < 500*time.Millisecond {
		t.Errorf("retried after %v", elapsed)
	}
	if n := count(t, db.Queue, "SELECT COUNT(DISTINCT active_job_id) FROM solid_queue_jobs"); n != 1 {
		t.Errorf("%d job ids, want the retry to keep its id", n)
	}
}

func TestShutdownReturnsUnfinishedJobs(t *testing.T) {
	db, _ := storetest.Open(t)
	running := make(chan struct{})
	w := newWorker(db.Queue, func(ctx context.Context, _ *queue.Job) error {
		close(running)
		<-ctx.Done()
		return ctx.Err()
	})
	if err := queue.Enqueue(t.Context(), db.Queue, queue.NewJob("CsvChunkJob", "csv_chunk", 1)); err != nil {
		t.Fatal(err)
	}
	stop := start(t, w)
	<-running
	stop()
	if n := count(t, db.Queue, "SELECT COUNT(*) FROM solid_queue_ready_executions"); n != 1 {
		t.Errorf("%d ready jobs, want the unfinished one back", n)
	}
	if n := count(t, db.Queue, "SELECT (SELECT COUNT(*) FROM solid_queue_claimed_executions) + (SELECT COUNT(*) FROM solid_queue_failed_executions) + (SELECT COUNT(*) FROM solid_queue_processes)"); n != 0 {
		t.Errorf("%d rows left behind", n)
	}
}

func TestDeadWorkersJobsAreFailed(t *testing.T) {
	db, _ := storetest.Open(t)
	if err := queue.Enqueue(t.Context(), db.Queue, queue.NewJob("CsvChunkJob", "csv_chunk", 1), queue.NewJob("CsvChunkJob", "csv_chunk", 2)); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		"INSERT INTO solid_queue_processes (id, kind, name, pid, last_heartbeat_at, created_at) VALUES (90, 'Worker', 'w', 1, UTC_TIMESTAMP() - INTERVAL 1 HOUR, UTC_TIMESTAMP())",
		"INSERT INTO solid_queue_claimed_executions (job_id, process_id, created_at) SELECT id, IF(id % 2, 90, 80), UTC_TIMESTAMP() FROM solid_queue_jobs",
		"DELETE FROM solid_queue_ready_executions",
	} {
		if _, err := db.Queue.ExecContext(t.Context(), q); err != nil {
			t.Fatal(err)
		}
	}
	start(t, newWorker(db.Queue, func(context.Context, *queue.Job) error { return nil }))
	eventually(t, "both claims to fail", func() bool { return count(t, db.Queue, "SELECT COUNT(*) FROM solid_queue_failed_executions") == 2 })
	if n := count(t, db.Queue, "SELECT COUNT(*) FROM solid_queue_failed_executions WHERE error LIKE '%ProcessPrunedError%' OR error LIKE '%ProcessMissingError%'"); n != 2 {
		t.Errorf("%d failures name the dead process", n)
	}
	if n := count(t, db.Queue, "SELECT COUNT(*) FROM solid_queue_processes WHERE id = 90"); n != 0 {
		t.Error("the dead process is still registered")
	}
}

func TestPausedQueueIsNotClaimed(t *testing.T) {
	db, _ := storetest.Open(t)
	if _, err := db.Queue.ExecContext(t.Context(), "INSERT INTO solid_queue_pauses (queue_name, created_at) VALUES ('csv_chunk', UTC_TIMESTAMP())"); err != nil {
		t.Fatal(err)
	}
	if err := queue.Enqueue(t.Context(), db.Queue, queue.NewJob("CsvChunkJob", "csv_chunk", 1), queue.NewJob("FileImportJob", "file_import", 1)); err != nil {
		t.Fatal(err)
	}
	start(t, newWorker(db.Queue, func(context.Context, *queue.Job) error { return nil }))
	eventually(t, "the other queue", func() bool {
		return count(t, db.Queue, "SELECT COUNT(*) FROM solid_queue_jobs WHERE finished_at IS NOT NULL AND queue_name = 'file_import'") == 1
	})
	time.Sleep(250 * time.Millisecond)
	if n := count(t, db.Queue, "SELECT COUNT(*) FROM solid_queue_ready_executions WHERE queue_name = 'csv_chunk'"); n != 1 {
		t.Error("a job on the paused queue was claimed")
	}
}

func TestRecurringCleanupRunsOncePerHour(t *testing.T) {
	db, _ := storetest.Open(t)
	at := time.Date(2026, 1, 2, 3, 12, 0, 0, time.UTC)
	for range 2 {
		if err := queue.EnqueueCleanup(t.Context(), db.Queue, at); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, db.Queue, "SELECT COUNT(*) FROM solid_queue_jobs"); n != 1 {
		t.Errorf("%d jobs, want 1", n)
	}
	if n := count(t, db.Queue, "SELECT COUNT(*) FROM solid_queue_recurring_executions WHERE run_at = ?", at); n != 1 {
		t.Errorf("%d recorded runs, want 1", n)
	}
}

func TestClearFinishedKeepsRecentAndUnfinishedJobs(t *testing.T) {
	db, _ := storetest.Open(t)
	if err := queue.Enqueue(t.Context(), db.Queue, queue.NewJob("A", "q", 1), queue.NewJob("B", "q", 1), queue.NewJob("C", "q", 1)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Queue.ExecContext(t.Context(), "UPDATE solid_queue_jobs SET finished_at = UTC_TIMESTAMP() - INTERVAL IF(class_name = 'A', 25, 23) HOUR WHERE class_name <> 'C'"); err != nil {
		t.Fatal(err)
	}
	if err := queue.ClearFinished(t.Context(), db.Queue); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db.Queue, "SELECT COUNT(*) FROM solid_queue_jobs WHERE class_name IN ('B', 'C')"); n != 2 || count(t, db.Queue, "SELECT COUNT(*) FROM solid_queue_jobs") != 2 {
		t.Error("only the job finished over a day ago should be gone")
	}
}

func TestNextCleanup(t *testing.T) {
	for in, want := range map[string]string{
		"2026-01-02T03:11:59Z": "2026-01-02T03:12:00Z",
		"2026-01-02T03:12:00Z": "2026-01-02T04:12:00Z",
		"2026-01-02T23:40:00Z": "2026-01-03T00:12:00Z",
	} {
		now, _ := time.Parse(time.RFC3339, in)
		if got := queue.NextCleanup(now).Format(time.RFC3339); got != want {
			t.Errorf("NextCleanup(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestJobID(t *testing.T) {
	j := queue.NewJob("CsvChunkJob", "csv_chunk", 1)
	j.Arguments = []any{"x"}
	if _, err := j.ID(); err == nil || !strings.Contains(err.Error(), "CsvChunkJob") {
		t.Errorf("ID() error = %v", err)
	}
}
