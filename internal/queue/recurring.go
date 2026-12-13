package queue

import (
	"context"
	"database/sql"
	"time"

	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

const (
	// CleanupClass 終わったジョブを定期的に消すジョブのクラス名。
	CleanupClass   = "SolidQueue::RecurringJob"
	cleanupCommand = "SolidQueue::Job.clear_finished_in_batches(sleep_between_batches: 0.3)"
	cleanupTask    = "clear_solid_queue_finished_jobs"
	cleanupMinute  = 12
	keepFinished   = 24 * time.Hour
	clearBatch     = 500
	clearPause     = 300 * time.Millisecond
)

// NextCleanup 次に片付けを積む時刻。
func NextCleanup(now time.Time) time.Time {
	at := now.UTC().Truncate(time.Hour).Add(cleanupMinute * time.Minute)
	if !at.After(now) {
		at = at.Add(time.Hour)
	}
	return at
}

// EnqueueCleanup 片付けのジョブを積む。同じ時刻の分を別のプロセスが積んでいれば何もしない。
func EnqueueCleanup(ctx context.Context, db *sql.DB, at time.Time) error {
	err := store.InTx(ctx, db, func(tx *sql.Tx) error {
		id, err := enqueue(ctx, tx, []*Job{NewJob(CleanupClass, "solid_queue_recurring", cleanupCommand)})
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO solid_queue_recurring_executions (job_id, task_key, run_at, created_at) VALUES (?, ?, ?, ?)", id, cleanupTask, at.UTC(), store.Now())
		return err
	})
	if store.IsDuplicate(err) {
		return nil
	}
	return err
}

// ClearFinished 終わってから1日たったジョブを消す。
func ClearFinished(ctx context.Context, db *sql.DB) error {
	before := store.Now().Add(-keepFinished)
	for {
		res, err := db.ExecContext(ctx, "DELETE FROM solid_queue_jobs WHERE finished_at IS NOT NULL AND finished_at < ? LIMIT ?", before, clearBatch)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		if !sleep(ctx, clearPause) {
			return ctx.Err()
		}
	}
}

func sleep(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
