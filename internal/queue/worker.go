package queue

import (
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/okamyuji/bulk_file_importer_go/internal/audit"
	"github.com/okamyuji/bulk_file_importer_go/internal/railsfmt"
	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

const (
	pollInterval      = 100 * time.Millisecond
	dispatchInterval  = time.Second
	dispatchBatch     = 500
	heartbeatInterval = time.Minute
	aliveThreshold    = 5 * time.Minute
	// maxErrorChars JSONのエスケープで1文字が6バイトになってもTEXT列に収まる長さ。
	maxErrorChars = 10000
)

// Handler ジョブ1件を実行する。
type Handler func(context.Context, *Job) error

// Worker ジョブの実行、予約の振り分け、死んだプロセスの後始末を受け持つ。
type Worker struct {
	DB      *sql.DB
	Threads int
	Handle  Handler
	Log     *audit.Logger
	// Recurring 定期実行のジョブも積む。
	Recurring bool
	// ShutdownTimeout 停止の指示から、実行中のジョブを打ち切るまでの猶予。
	ShutdownTimeout time.Duration
	// DispatchInterval 予約を見る間隔。0なら1秒。
	DispatchInterval time.Duration

	process atomic.Int64
}

// Run ctxが終わるまで動かす。終わりきらなかったジョブはキューに戻す。
func (w *Worker) Run(ctx context.Context) error {
	if err := w.register(ctx); err != nil {
		return err
	}
	w.logError(ctx, "orphaned jobs", w.failOrphans(ctx))

	// 実行中のジョブと後始末は、停止の指示のあとも猶予の間は動かす。
	jobs, abort := context.WithCancel(context.WithoutCancel(ctx))
	defer abort()

	var loops, running sync.WaitGroup
	loops.Go(func() { w.every(ctx, cmp.Or(w.DispatchInterval, dispatchInterval), "dispatch", w.dispatch) })
	loops.Go(func() { w.every(ctx, heartbeatInterval, "heartbeat", w.heartbeat) })
	loops.Go(func() { w.every(ctx, aliveThreshold, "prune", w.prune) })
	if w.Recurring {
		loops.Go(func() { w.recur(ctx) })
	}
	w.poll(ctx, jobs, &running)
	loops.Wait()

	done := make(chan struct{})
	go func() { running.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(w.ShutdownTimeout):
	}
	// 次のワーカーが同じジョブを始める前に、打ち切ったジョブの終わりを待つ。
	abort()
	<-done
	return w.deregister(context.WithoutCancel(ctx))
}

func (w *Worker) logError(ctx context.Context, what string, err error) {
	if err != nil && ctx.Err() == nil {
		w.Log.Error(ctx, "[SolidQueue] %s failed: %v", what, err)
	}
}

func (w *Worker) every(ctx context.Context, interval time.Duration, what string, f func(context.Context) error) {
	for {
		w.logError(ctx, what, f(ctx))
		if !sleep(ctx, interval) {
			return
		}
	}
}

func (w *Worker) recur(ctx context.Context) {
	for {
		at := NextCleanup(time.Now())
		if !sleep(ctx, time.Until(at)) {
			return
		}
		w.logError(ctx, "recurring task", EnqueueCleanup(ctx, w.DB, at))
	}
}

func (w *Worker) poll(ctx, jobs context.Context, running *sync.WaitGroup) {
	slots := make(chan struct{}, w.Threads)
	freed := make(chan struct{}, 1)
	for ctx.Err() == nil {
		if idle := w.Threads - len(slots); idle > 0 {
			claimed, err := w.claim(ctx, idle)
			w.logError(ctx, "claim", err)
			for _, e := range claimed {
				slots <- struct{}{}
				running.Go(func() {
					w.perform(jobs, e)
					<-slots
					select {
					case freed <- struct{}{}:
					default:
					}
				})
			}
			if len(claimed) > 0 {
				continue
			}
		}
		select {
		case <-ctx.Done():
		case <-freed:
		case <-time.After(pollInterval):
		}
	}
}

func (w *Worker) claim(ctx context.Context, limit int) (claimed []execution, err error) {
	err = store.InTx(ctx, w.DB, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT job_id FROM solid_queue_ready_executions
			WHERE queue_name NOT IN (SELECT queue_name FROM solid_queue_pauses)
			ORDER BY priority, job_id LIMIT ? FOR UPDATE OF solid_queue_ready_executions SKIP LOCKED`, limit)
		if err != nil {
			return err
		}
		ids, err := collect[int64](rows)
		if err != nil || len(ids) == 0 {
			return err
		}
		now, process := store.Now(), w.process.Load()
		var values []any
		for _, id := range ids {
			values = append(values, id, process, now)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO solid_queue_claimed_executions (job_id, process_id, created_at) VALUES "+tuples(len(ids), 3), values...); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM solid_queue_ready_executions WHERE job_id IN "+tuples(1, len(ids)), ids...); err != nil {
			return err
		}
		if rows, err = tx.QueryContext(ctx, "SELECT id, COALESCE(arguments, '') FROM solid_queue_jobs WHERE id IN "+tuples(1, len(ids))+" ORDER BY priority, id", ids...); err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e execution
			if err := rows.Scan(&e.id, &e.body); err != nil {
				return err
			}
			claimed = append(claimed, e)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

// collect 1列の結果を、プレースホルダーにそのまま渡せる形で集める。
func collect[T any](rows *sql.Rows) ([]any, error) {
	defer rows.Close()
	var list []any
	for rows.Next() {
		var v T
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, rows.Err()
}

func (w *Worker) perform(ctx context.Context, e execution) {
	j, err := e.decode()
	if err == nil {
		j.ProviderJobID = &e.id
		j.Executions++
		ctx, _ = audit.With(ctx, "job:"+j.JobID, fmt.Sprintf("[ActiveJob] [%s] [%s] ", j.Class, j.JobID))
		err = w.run(ctx, j)
	}
	if ctx.Err() != nil {
		return
	}
	var next *Job
	var body []byte
	if r, ok := errors.AsType[*retry](err); ok {
		if next, body, err = e.again(j, r.delay); err == nil {
			w.Log.Info(ctx, "Retrying %s (Job ID: %s) after %d attempts in %.0f seconds.", j.Class, j.JobID, j.Executions, r.delay.Seconds())
		}
	}
	if err != nil {
		w.Log.Error(ctx, "Error performing %s (Job ID: %s): %s: %v", j.name(), j.id(), className(err), err)
		w.logError(ctx, "recording a failure", w.finalize(ctx, e.id, func(tx *sql.Tx) error { return fail(ctx, tx, e.id, err) }))
		return
	}
	w.logError(ctx, "finishing a job", w.finalize(ctx, e.id, func(tx *sql.Tx) error {
		if next != nil {
			if _, err := enqueue(ctx, tx, []*Job{next}); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "UPDATE solid_queue_jobs SET arguments = ? WHERE id = ?", body, e.id); err != nil {
				return err
			}
		}
		now := store.Now()
		_, err := tx.ExecContext(ctx, "UPDATE solid_queue_jobs SET finished_at = ?, updated_at = ? WHERE id = ?", now, now, e.id)
		return err
	}))
}

func (j *Job) name() string {
	if j == nil {
		return "(unreadable job)"
	}
	return j.Class
}

func (j *Job) id() string {
	if j == nil {
		return ""
	}
	return j.JobID
}

func (w *Worker) run(ctx context.Context, j *Job) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = rubycompat.Errorf("RuntimeError", "panic: %v", r)
		}
	}()
	return w.Handle(ctx, j)
}

// finalize 実行権がまだ残っているときだけ結果を記録し、実行権を消す。
func (w *Worker) finalize(ctx context.Context, jobID int64, record func(*sql.Tx) error) error {
	return store.InTx(ctx, w.DB, func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRowContext(ctx, "SELECT id FROM solid_queue_claimed_executions WHERE job_id = ? FOR UPDATE", jobID).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := record(tx); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM solid_queue_claimed_executions WHERE id = ?", id)
		return err
	})
}

func className(err error) string {
	if f, ok := errors.AsType[*rubycompat.Error](err); ok {
		return f.Class
	}
	return "StandardError"
}

func fail(ctx context.Context, tx *sql.Tx, jobID int64, cause error) error {
	body := railsfmt.HTMLSafeJSON(struct {
		Class     string   `json:"exception_class"`
		Message   string   `json:"message"`
		Backtrace []string `json:"backtrace"`
	}{className(cause), audit.Truncate(cause.Error(), maxErrorChars), []string{}})
	_, err := tx.ExecContext(ctx, "INSERT INTO solid_queue_failed_executions (job_id, error, created_at) VALUES (?, ?, ?)", jobID, body, store.Now())
	return err
}

// dispatch 時刻が来た予約を実行待ちに移す。
func (w *Worker) dispatch(ctx context.Context) error {
	for {
		n, err := w.dispatchOnce(ctx)
		if err != nil || n < dispatchBatch {
			return err
		}
	}
}

func (w *Worker) dispatchOnce(ctx context.Context) (n int, err error) {
	err = store.InTx(ctx, w.DB, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT job_id FROM solid_queue_scheduled_executions WHERE scheduled_at <= ? ORDER BY scheduled_at, priority, job_id LIMIT ? FOR UPDATE SKIP LOCKED", store.Now(), dispatchBatch)
		if err != nil {
			return err
		}
		ids, err := collect[int64](rows)
		if n = len(ids); err != nil || n == 0 {
			return err
		}
		return move(ctx, tx, "solid_queue_scheduled_executions", ids)
	})
	return n, err
}

// move ジョブを実行待ちにし、元のテーブルから消す。
func move(ctx context.Context, tx *sql.Tx, from string, jobIDs []any) error {
	in := tuples(1, len(jobIDs))
	if _, err := tx.ExecContext(ctx, "INSERT INTO solid_queue_ready_executions (job_id, queue_name, priority, created_at) SELECT id, queue_name, priority, ? FROM solid_queue_jobs WHERE id IN "+in, append([]any{store.Now()}, jobIDs...)...); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM "+from+" WHERE job_id IN "+in, jobIDs...)
	return err
}

func (w *Worker) register(ctx context.Context) error {
	host, err := os.Hostname()
	if err != nil {
		return err
	}
	suffix := make([]byte, 10)
	rand.Read(suffix)
	now := store.Now()
	res, err := w.DB.ExecContext(ctx, "INSERT INTO solid_queue_processes (kind, name, pid, hostname, metadata, last_heartbeat_at, created_at) VALUES ('Worker', ?, ?, ?, ?, ?, ?)",
		"worker-"+hex.EncodeToString(suffix), os.Getpid(), host, fmt.Sprintf(`{"polling_interval":0.1,"queues":"*","pool_type":"thread","pool_size":%d}`, w.Threads), now, now)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	w.process.Store(id)
	return err
}

func (w *Worker) heartbeat(ctx context.Context) error {
	res, err := w.DB.ExecContext(ctx, "UPDATE solid_queue_processes SET last_heartbeat_at = ? WHERE id = ?", store.Now(), w.process.Load())
	if err != nil {
		return err
	}
	// 長く止まっていた間に別のプロセスが登録を消していれば、登録し直す。
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return w.register(ctx)
}

func (w *Worker) deregister(ctx context.Context) error {
	return store.InTx(ctx, w.DB, func(tx *sql.Tx) error {
		process := w.process.Load()
		rows, err := tx.QueryContext(ctx, "SELECT job_id FROM solid_queue_claimed_executions WHERE process_id = ? FOR UPDATE", process)
		if err != nil {
			return err
		}
		ids, err := collect[int64](rows)
		if err != nil {
			return err
		}
		if len(ids) > 0 {
			if err := move(ctx, tx, "solid_queue_claimed_executions", ids); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, "DELETE FROM solid_queue_processes WHERE id = ?", process)
		return err
	})
}

// prune 生存報告が途絶えたプロセスを消し、実行中だったジョブを失敗にする。
func (w *Worker) prune(ctx context.Context) error {
	return store.InTx(ctx, w.DB, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, "SELECT id, last_heartbeat_at FROM solid_queue_processes WHERE last_heartbeat_at <= ? AND id <> ? FOR UPDATE SKIP LOCKED", store.Now().Add(-aliveThreshold), w.process.Load())
		if err != nil {
			return err
		}
		defer rows.Close()
		dead := map[int64]time.Time{}
		for rows.Next() {
			var id int64
			var last time.Time
			if err := rows.Scan(&id, &last); err != nil {
				return err
			}
			dead[id] = last
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for id, last := range dead {
			cause := rubycompat.Errorf("SolidQueue::Processes::ProcessPrunedError", "Process was found dead and pruned (last heartbeat at: %s)", last.Format("2006-01-02 15:04:05 UTC"))
			if err := failClaims(ctx, tx, "process_id = ?", cause, id); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "DELETE FROM solid_queue_processes WHERE id = ?", id); err != nil {
				return err
			}
		}
		return nil
	})
}

func (w *Worker) failOrphans(ctx context.Context) error {
	return store.InTx(ctx, w.DB, func(tx *sql.Tx) error {
		return failClaims(ctx, tx, "process_id IS NULL OR process_id NOT IN (SELECT id FROM solid_queue_processes)",
			rubycompat.Errorf("SolidQueue::Processes::ProcessMissingError", "The process that was running this job no longer exists"))
	})
}

func failClaims(ctx context.Context, tx *sql.Tx, where string, cause error, args ...any) error {
	rows, err := tx.QueryContext(ctx, "SELECT job_id FROM solid_queue_claimed_executions WHERE "+where+" FOR UPDATE", args...)
	if err != nil {
		return err
	}
	ids, err := collect[int64](rows)
	if err != nil || len(ids) == 0 {
		return err
	}
	for _, id := range ids {
		if err := fail(ctx, tx, id.(int64), cause); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, "DELETE FROM solid_queue_claimed_executions WHERE job_id IN "+tuples(1, len(ids)), ids...)
	return err
}
