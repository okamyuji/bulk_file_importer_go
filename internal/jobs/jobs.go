// Package jobs 取り込みの分割、行の書き込み、完了処理のジョブ。
package jobs

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"
	"time"

	"github.com/okamyuji/bulk_file_importer_go/internal/audit"
	"github.com/okamyuji/bulk_file_importer_go/internal/importer"
	"github.com/okamyuji/bulk_file_importer_go/internal/queue"
	"github.com/okamyuji/bulk_file_importer_go/internal/railsfmt"
	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
	"github.com/okamyuji/bulk_file_importer_go/internal/storage"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

const (
	importClass    = "FileImportJob"
	csvClass       = "CsvChunkJob"
	binaryClass    = "BinaryChunkJob"
	finalizerClass = "FileImportFinalizerJob"
	analyzeClass   = "ActiveStorage::AnalyzeJob"

	blobGID       = "gid://bulk-file-importer/ActiveStorage::Blob/"
	maxAttempts   = 3
	retryJitter   = 0.15
	maxAuditChars = 200
)

// Runner ジョブを実行する。
type Runner struct {
	DB  *store.DB
	S3  *storage.Store
	Log *audit.Logger
	// Enqueue ジョブの積み先。nilならDBのキューに積む。
	Enqueue func(context.Context, ...*queue.Job) error
}

func (r *Runner) enqueue(ctx context.Context, list ...*queue.Job) error {
	if r.Enqueue != nil {
		return r.Enqueue(ctx, list...)
	}
	return queue.Enqueue(ctx, r.DB.Queue, list...)
}

// Import 取り込みを始めるジョブ。
func Import(importID int64) *queue.Job { return queue.NewJob(importClass, "file_import", importID) }

// Analyze 動画と音声の属性を調べるジョブ。
func Analyze(blobID int64) *queue.Job {
	return queue.NewJob(analyzeClass, "default", map[string]string{"_aj_globalid": blobGID + strconv.FormatInt(blobID, 10)})
}

func finalizer(importID int64) *queue.Job {
	return queue.NewJob(finalizerClass, "file_import", importID)
}

// ForChunks 分割ごとのジョブを作る。
func ForChunks(f *store.FileImport, chunks []*store.Chunk) ([]*queue.Job, error) {
	var class string
	switch f.InputKind {
	case importer.KindCSV:
		class = csvClass
	case importer.KindBinary:
		class = binaryClass
	default:
		return nil, unknownKind("input_kind", f.InputKind)
	}
	var list []*queue.Job
	for _, c := range chunks {
		list = append(list, queue.NewJob(class, "csv_chunk", c.ID))
	}
	return list, nil
}

func unknownKind(column, value string) error {
	return rubycompat.ArgumentErrorf("unknown %s: %s", column, rubycompat.Inspect(value))
}

// Handle ジョブの種類ごとの処理に振り分ける。
func (r *Runner) Handle(ctx context.Context, j *queue.Job) error {
	err := r.dispatch(ctx, j)
	if err == nil {
		return nil
	}
	if (j.Class == csvClass || j.Class == binaryClass) && j.Executions < maxAttempts {
		return j.RetryAfter(retryDelay(j.Executions))
	}
	return rubyError(err)
}

// retryDelay Active Jobのpolynomially_longer。回数の4乗に揺らぎと2秒を足す。
func retryDelay(executions int) time.Duration {
	base := float64(executions * executions * executions * executions)
	return time.Duration((base + rand.Float64()*base*retryJitter + 2) * float64(time.Second))
}

func (r *Runner) dispatch(ctx context.Context, j *queue.Job) error {
	switch j.Class {
	case queue.CleanupClass:
		return queue.ClearFinished(ctx, r.DB.Queue)
	case analyzeClass:
		return r.analyze(ctx, j)
	}
	id, err := j.ID()
	if err != nil {
		return rubycompat.ArgumentErrorf("%v", err)
	}
	switch j.Class {
	case importClass:
		return r.split(ctx, id)
	case csvClass:
		return r.chunk(ctx, j, id, r.importRows)
	case binaryClass:
		return r.chunk(ctx, j, id, r.verifyBytes)
	case finalizerClass:
		return r.finalize(ctx, id)
	}
	return rubycompat.Errorf("SolidQueue::Job::ClassMissingError", "Job class %s could not be resolved", rubycompat.Inspect(j.Class))
}

// shortcut: ffprobeがない環境と同じ結果だけを書く。動画の幅や長さを使う機能ができたら解析を足す。
func (r *Runner) analyze(ctx context.Context, j *queue.Job) error {
	var gid string
	if len(j.Arguments) > 0 {
		if m, ok := j.Arguments[0].(map[string]any); ok {
			gid, _ = m["_aj_globalid"].(string)
		}
	}
	number, ok := strings.CutPrefix(gid, blobGID)
	id, err := strconv.ParseInt(number, 10, 64)
	if !ok || err != nil {
		return rubycompat.Errorf("ActiveJob::DeserializationError", "unexpected arguments %v", j.Arguments)
	}
	return r.DB.UpdateBlobMetadata(ctx, id, `{"identified":true,"audio":false,"video":false,"analyzed":true}`)
}

func (r *Runner) findImport(ctx context.Context, id int64) (*store.FileImport, error) {
	f, err := r.DB.Import(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, rubycompat.Errorf("ActiveRecord::RecordNotFound", "Couldn't find FileImport with 'id'=%d", id)
	}
	return f, err
}

func (r *Runner) auditFailure(ctx context.Context, event string, err error, payload ...any) {
	e := rubyError(err)
	r.Log.Event(ctx, event, append(payload, "error_class", e.Class, "error_message", audit.Truncate(e.Message, maxAuditChars))...)
}

func jsonText(v any) string { return string(railsfmt.HTMLSafeJSON(v)) }

func fatalDetails(err error) string {
	return fmt.Sprintf(`[{"fatal": %s}]`, jsonText(rubyError(err).Class))
}
