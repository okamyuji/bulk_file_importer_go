// Package queue Solid Queueと同じテーブルでジョブを受け渡す。
package queue

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/okamyuji/bulk_file_importer_go/internal/railsfmt"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
	"github.com/okamyuji/bulk_file_importer_go/internal/uuid"
)

const jobTimeLayout = "2006-01-02T15:04:05.000000000Z"

// Job Active Jobの書式で保存されるジョブ。
type Job struct {
	Class               string           `json:"job_class"`
	JobID               string           `json:"job_id"`
	ProviderJobID       *int64           `json:"provider_job_id"`
	Queue               string           `json:"queue_name"`
	Priority            *int64           `json:"priority"`
	Arguments           []any            `json:"arguments"`
	Executions          int              `json:"executions"`
	ExceptionExecutions map[string]int64 `json:"exception_executions"`
	Locale              string           `json:"locale"`
	Timezone            string           `json:"timezone"`
	EnqueuedAt          string           `json:"enqueued_at"`
	ScheduledAt         string           `json:"scheduled_at"`

	runAt time.Time
}

// NewJob すぐに動かすジョブを作る。
func NewJob(class, queue string, args ...any) *Job {
	return &Job{Class: class, JobID: uuid.New(), Queue: queue, Arguments: args, ExceptionExecutions: map[string]int64{}, Locale: "en", Timezone: "UTC"}
}

// ID 先頭の引数を主キーとして読む。
func (j *Job) ID() (int64, error) {
	if len(j.Arguments) > 0 {
		switch n := j.Arguments[0].(type) {
		case float64:
			return int64(n), nil
		case int64:
			return n, nil
		}
	}
	return 0, fmt.Errorf("%s: unexpected arguments %v", j.Class, j.Arguments)
}

type retry struct{ delay time.Duration }

func (r *retry) Error() string { return fmt.Sprintf("retry in %v", r.delay) }

// RetryAfter ハンドラーが返すと、失敗にせず待ってからもう一度動かす。
func (j *Job) RetryAfter(delay time.Duration) error { return &retry{delay} }

// Enqueue ジョブをまとめて積む。
func Enqueue(ctx context.Context, db *sql.DB, jobs ...*Job) error {
	if len(jobs) == 0 {
		return nil
	}
	return store.InTx(ctx, db, func(tx *sql.Tx) error {
		_, err := enqueue(ctx, tx, jobs)
		return err
	})
}

func enqueue(ctx context.Context, tx *sql.Tx, jobs []*Job) (firstID int64, err error) {
	now := store.Now()
	var step int64
	if err := tx.QueryRowContext(ctx, "SELECT @@session.auto_increment_increment").Scan(&step); err != nil {
		return 0, err
	}
	var rows []any
	for _, j := range jobs {
		if j.runAt.IsZero() {
			j.runAt = now
		}
		j.EnqueuedAt, j.ScheduledAt = now.Format(jobTimeLayout), j.runAt.UTC().Format(jobTimeLayout)
		rows = append(rows, j.Queue, j.Class, railsfmt.HTMLSafeJSON(j), j.priority(), j.JobID, j.runAt, now, now)
	}
	res, err := tx.ExecContext(ctx, "INSERT INTO solid_queue_jobs (queue_name, class_name, arguments, priority, active_job_id, scheduled_at, created_at, updated_at) VALUES "+tuples(len(jobs), 8), rows...)
	if err != nil {
		return 0, err
	}
	if firstID, err = res.LastInsertId(); err != nil {
		return 0, err
	}
	var ready, scheduled []any
	for i, j := range jobs {
		id := firstID + int64(i)*step
		if j.runAt.After(now) {
			scheduled = append(scheduled, id, j.Queue, j.priority(), j.runAt, now)
		} else {
			ready = append(ready, id, j.Queue, j.priority(), now)
		}
	}
	if ready != nil {
		if _, err := tx.ExecContext(ctx, "INSERT INTO solid_queue_ready_executions (job_id, queue_name, priority, created_at) VALUES "+tuples(len(ready)/4, 4), ready...); err != nil {
			return 0, err
		}
	}
	if scheduled != nil {
		if _, err := tx.ExecContext(ctx, "INSERT INTO solid_queue_scheduled_executions (job_id, queue_name, priority, scheduled_at, created_at) VALUES "+tuples(len(scheduled)/5, 5), scheduled...); err != nil {
			return 0, err
		}
	}
	return firstID, nil
}

func (j *Job) priority() int64 {
	if j.Priority == nil {
		return 0
	}
	return *j.Priority
}

func tuples(rows, columns int) string {
	one := "(?" + strings.Repeat(", ?", columns-1) + ")"
	return one + strings.Repeat(", "+one, rows-1)
}

// execution 実行権を得たジョブの行。
type execution struct {
	id   int64
	body []byte
}

func (e execution) decode() (*Job, error) {
	var j Job
	if err := json.Unmarshal(e.body, &j); err != nil {
		return nil, err
	}
	if j.ExceptionExecutions == nil {
		j.ExceptionExecutions = map[string]int64{}
	}
	return &j, nil
}

// again 次の試行のジョブと、今回の行に書き戻す引数を作る。
func (e execution) again(run *Job, delay time.Duration) (next *Job, finished []byte, err error) {
	original, err := e.decode()
	if err != nil {
		return nil, nil, err
	}
	copied := *run
	copied.ExceptionExecutions = maps.Clone(run.ExceptionExecutions)
	copied.ExceptionExecutions["[StandardError]"]++
	copied.runAt = time.Now().Add(delay)
	// Solid Queueは再試行した行にも例外の回数を残す。
	original.ExceptionExecutions = copied.ExceptionExecutions
	return &copied, railsfmt.HTMLSafeJSON(original), nil
}
