package jobs

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/okamyuji/bulk_file_importer_go/internal/audit"
	"github.com/okamyuji/bulk_file_importer_go/internal/importer"
	"github.com/okamyuji/bulk_file_importer_go/internal/queue"
	"github.com/okamyuji/bulk_file_importer_go/internal/rcsv"
	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

const batchSize = 100

// chunk 分割1つを処理する。失敗したら分割に記録し、最後の試行なら完了処理につなぐ。
func (r *Runner) chunk(ctx context.Context, j *queue.Job, id int64, process func(context.Context, *store.Chunk) error) error {
	c, err := r.DB.Chunk(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return rubycompat.Errorf("ActiveRecord::RecordNotFound", "Couldn't find FileImportChunk with 'id'=%d", id)
	}
	if err != nil {
		return err
	}
	audit.From(ctx).FileImportID = c.FileImportID
	// ジョブは2回届くことがあるため、成功済みの分割は処理しない。
	if c.Done() {
		if j.Class == csvClass {
			return r.resumeFinalizer(ctx, c.FileImportID)
		}
		return nil
	}
	if err = r.DB.UpdateChunk(ctx, r.DB.App, c, store.Set{"status", store.Processing}); err == nil {
		err = process(ctx, c)
	}
	if err == nil || ctx.Err() != nil {
		return err
	}

	// 行と残数は保存済みなので、失敗とは記録せず、再試行で完了処理だけを積む。
	if saved, ok := errors.AsType[savedError](err); ok {
		return saved.error
	}
	return r.chunkFailed(ctx, j, c, err)
}

// resumeFinalizer 前の実行が、残数を0にしてから完了処理を積むまでの間に止まっていれば積み直す。
func (r *Runner) resumeFinalizer(ctx context.Context, importID int64) error {
	f, err := r.findImport(ctx, importID)
	if err != nil || f.RemainingChunks != 0 || f.Finished() {
		return err
	}
	return r.enqueue(ctx, finalizer(f.ID))
}

// savedError 行と残数を保存した後の失敗。
type savedError struct{ error }

func (r *Runner) chunkFailed(ctx context.Context, j *queue.Job, c *store.Chunk, cause error) error {
	event := "csv_chunk.failed"
	if j.Class == binaryClass {
		event = "binary_chunk.failed"
	}
	// 完了処理は未完了の分割があると何もせず終わるため、先に失敗を確定させる。
	if err := r.DB.FailChunk(ctx, c.ID, fatalDetails(cause), c.RetryCount+1); err != nil {
		return err
	}
	r.auditFailure(ctx, event, cause, "chunk_id", c.ID)
	if j.Executions < maxAttempts {
		return cause
	}
	last := true
	if j.Class == csvClass {
		var err error
		if last, err = r.DB.FinishChunk(ctx, c.FileImportID, func(*sql.Tx) error { return nil }); err != nil {
			return err
		}
	}
	if last {
		if err := r.enqueue(ctx, finalizer(c.FileImportID)); err != nil {
			return err
		}
	}
	return cause
}

// verifyBytes 保存した分割を読み直し、チェックサムを記録する。
func (r *Runner) verifyBytes(ctx context.Context, c *store.Chunk) error {
	digest := sha256.New()
	if _, err := r.copyObject(ctx, digest, c.S3Key); err != nil {
		return err
	}
	if err := r.DB.UpdateChunk(ctx, r.DB.App, c, store.Set{"status", store.Completed, "processed_rows", 0, "failed_rows", 0,
		"checksum", hex.EncodeToString(digest.Sum(nil)), "error_details", nil}); err != nil {
		return err
	}
	r.Log.Event(ctx, "binary_chunk.completed", "chunk_id", c.ID, "chunk_index", c.ChunkIndex, "byte_size", c.ByteSize)
	if err := r.broadcastChunkCompleted(ctx, c); err != nil {
		return err
	}
	// 完了処理は全分割の状態を自分で確かめるので、分割ごとに積んでよい。
	return r.enqueue(ctx, finalizer(c.FileImportID))
}

func (r *Runner) copyObject(ctx context.Context, w io.Writer, key string) (int64, error) {
	body, err := r.S3.Get(ctx, key)
	if err != nil {
		return 0, err
	}
	defer body.Close()
	return io.Copy(w, body)
}

type rowFailure struct {
	Row            any      `json:"row"`
	Errors         []string `json:"errors"`
	IdempotencyKey string   `json:"idempotency_key,omitempty"`
}

// importRows 分割の行を検証し、まとめて書き込む。行単位の失敗は記録して続ける。
func (r *Runner) importRows(ctx context.Context, c *store.Chunk) error {
	f, err := r.findImport(ctx, c.FileImportID)
	if err != nil {
		return err
	}
	var table string
	switch f.TargetKind {
	case importer.SalesRecord:
		table = "sales_records"
	case importer.LedgerEntry:
		table = "ledger_entries"
	default:
		return unknownKind("target_kind", f.TargetKind)
	}
	var text strings.Builder
	if _, err := r.copyObject(ctx, &text, c.S3Key); err != nil {
		return err
	}
	csv, err := rcsv.Parse(text.String(), rcsv.Liberal)
	if err != nil {
		return err
	}
	failures, err := r.writeRows(ctx, f, table, *c.StartRow, csv)
	if err != nil {
		return err
	}
	return r.saveRows(ctx, f, c, len(csv.Rows)-len(failures), failures)
}

// saveRows 分割の結果を保存して知らせ、残りを0にしたジョブだけが完了処理を積む。
func (r *Runner) saveRows(ctx context.Context, f *store.FileImport, c *store.Chunk, processed int, failures []rowFailure) error {
	status := store.Completed
	if len(failures) > 0 {
		status = store.CompletedWithErrors
	}
	// 別々に保存すると、間でワーカーが止まったときに残数が減らず、取り込みがprocessingのまま残る。
	last, err := r.DB.FinishChunk(ctx, f.ID, func(tx *sql.Tx) error {
		return r.DB.UpdateChunk(ctx, tx, c, store.Set{"status", status, "processed_rows", processed, "failed_rows", len(failures), "error_details", jsonText(failures)})
	})
	if err != nil {
		return err
	}
	r.Log.Event(ctx, "csv_chunk.completed", "chunk_id", c.ID, "chunk_index", c.ChunkIndex, "status", status, "processed_rows", processed, "failed_rows", len(failures))
	if err := r.broadcastChunkCompleted(ctx, c); err != nil {
		return savedError{err}
	}
	r.Log.Info(ctx, "[CsvChunkJob] chunk_completed id=%d processed=%d failed=%d status=%s", c.ID, processed, len(failures), status)

	if last {
		if err := r.enqueue(ctx, finalizer(f.ID)); err != nil {
			return savedError{err}
		}
	}
	return nil
}

// writeRows 検証を通った行を書き込み、通らなかった行を返す。firstは先頭行の番号。
func (r *Runner) writeRows(ctx context.Context, f *store.FileImport, table string, first int64, csv rcsv.Table) ([]rowFailure, error) {
	failures := []rowFailure{}
	var batch []importer.Record
	flush := func() error {
		failed, err := r.flush(ctx, table, f.ID, batch)
		failures = append(failures, failed...)
		batch = nil
		return err
	}
	for i := range csv.Rows {
		// LFのファイルに混ざったCRは区切りにならず、次の行が余分な列として黙って消える。
		if csv.HasExtra(i) {
			failures = append(failures, rowFailure{Row: first + int64(i), Errors: []string{"row has more columns than the header"}})
			continue
		}
		if csv.HasUnclosedQuote(i) {
			failures = append(failures, rowFailure{Row: first + int64(i), Errors: []string{"row has an unclosed quote"}})
			continue
		}
		record, err := importer.MapRow(f.TargetKind, func(header string) *string { return csv.Get(i, header) }, f.IdempotencyKey, time.Now())
		if rowErr, ok := errors.AsType[*importer.RowError](err); ok {
			failures = append(failures, rowFailure{Row: first + int64(i), Errors: rowErr.Messages})
			continue
		}
		if err != nil {
			return nil, err
		}
		if batch = append(batch, record); len(batch) == batchSize {
			if err := flush(); err != nil {
				return nil, err
			}
		}
	}
	if len(batch) > 0 {
		if err := flush(); err != nil {
			return nil, err
		}
	}
	return failures, nil
}

// flush まとめて書き込む。DBが拒んだら1行ずつ書き直し、拒まれた行だけを返す。
func (r *Runner) flush(ctx context.Context, table string, importID int64, batch []importer.Record) ([]rowFailure, error) {
	var columns []string
	for _, a := range batch[0].Attrs {
		columns = append(columns, a.Name)
	}
	columns = append(columns, "file_import_id", "created_at", "updated_at")
	now := store.Now()
	rows := make([][]any, len(batch))
	for i, record := range batch {
		for _, a := range record.Attrs {
			rows[i] = append(rows[i], a.Value)
		}
		rows[i] = append(rows[i], importID, now, now)
	}
	err := r.DB.UpsertRows(ctx, table, columns, rows)
	if !store.Rejected(err) {
		return nil, err
	}
	r.Log.Warn(ctx, "[CsvChunkJob] batch upsert failed, falling back row-by-row: %s", rubyError(err).Class)
	var failed []rowFailure
	for i := range rows {
		if err := r.DB.UpsertRows(ctx, table, columns, rows[i:i+1]); err != nil {
			failed = append(failed, rowFailure{"db_fallback", []string{"could not be saved (" + rubyError(err).Class + ")"}, batch[i].IdempotencyKey()})
		}
	}
	return failed, ctx.Err()
}
