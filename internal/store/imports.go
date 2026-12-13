package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"
)

// 取り込みと分割の状態。
const (
	Pending             = "pending"
	Splitting           = "splitting"
	Processing          = "processing"
	Completed           = "completed"
	CompletedWithErrors = "completed_with_errors"
	PartiallyFailed     = "partially_failed"
	Failed              = "failed"
)

// FileImport アップロード1件。
type FileImport struct {
	ID, UserID                                                                    int64
	FileName, InputKind, TargetKind                                               string
	ContentType                                                                   *string
	ByteSize                                                                      int64
	Status                                                                        string
	TotalRows, ProcessedRows, FailedRows                                          int64
	TotalBytes, ProcessedBytes, FailedBytes                                       int64
	TotalChunks, RemainingChunks                                                  int64
	IdempotencyKey                                                                string
	SourceChecksum, ReassembledS3Key, ReassembledChecksum, ErrorMessage, S3Prefix *string
	CreatedAt, UpdatedAt                                                          time.Time
}

const importColumns = "id, user_id, file_name, input_kind, target_kind, content_type, byte_size, status, total_rows, processed_rows, failed_rows, total_bytes, processed_bytes, failed_bytes, total_chunks, remaining_chunks, idempotency_key, source_checksum, reassembled_s3_key, reassembled_checksum, error_message, s3_prefix, created_at, updated_at"

func (f *FileImport) fields() []any {
	return []any{&f.ID, &f.UserID, &f.FileName, &f.InputKind, &f.TargetKind, &f.ContentType, &f.ByteSize, &f.Status, &f.TotalRows, &f.ProcessedRows, &f.FailedRows, &f.TotalBytes, &f.ProcessedBytes, &f.FailedBytes, &f.TotalChunks, &f.RemainingChunks, &f.IdempotencyKey, &f.SourceChecksum, &f.ReassembledS3Key, &f.ReassembledChecksum, &f.ErrorMessage, &f.S3Prefix, &f.CreatedAt, &f.UpdatedAt}
}

// Binary 画像または動画の取り込みかどうか。
func (f *FileImport) Binary() bool { return f.InputKind == "binary" }

// Finished これ以上ジョブが動かない状態かどうか。
func (f *FileImport) Finished() bool {
	return slices.Contains([]string{Completed, CompletedWithErrors, PartiallyFailed, Failed}, f.Status)
}

// Prefix S3上の置き場所。
func (f *FileImport) Prefix() string {
	if f.S3Prefix != nil && *f.S3Prefix != "" {
		return *f.S3Prefix
	}
	return fmt.Sprintf("imports/%s/%d", f.InputKind, f.ID)
}

// Import 取り込みを1件読む。
func (d *DB) Import(ctx context.Context, id int64) (*FileImport, error) {
	var f FileImport
	err := d.App.QueryRowContext(ctx, "SELECT "+importColumns+" FROM file_imports WHERE id = ?", id).Scan(f.fields()...)
	return &f, err
}

// RecentImports 利用者の取り込みを新しい順に返す。
func (d *DB) RecentImports(ctx context.Context, userID int64, limit int) ([]*FileImport, error) {
	rows, err := d.App.QueryContext(ctx, "SELECT "+importColumns+" FROM file_imports WHERE user_id = ? ORDER BY created_at DESC LIMIT ?", userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []*FileImport{}
	for rows.Next() {
		var f FileImport
		if err := rows.Scan(f.fields()...); err != nil {
			return nil, err
		}
		list = append(list, &f)
	}
	return list, rows.Err()
}

// CreateImport 取り込みを登録する。
func (d *DB) CreateImport(ctx context.Context, f *FileImport) error {
	f.CreatedAt = Now()
	f.UpdatedAt = f.CreatedAt
	id, err := insert(ctx, d.App, "file_imports", Set{"user_id", f.UserID, "file_name", f.FileName, "input_kind", f.InputKind, "target_kind", f.TargetKind,
		"content_type", f.ContentType, "byte_size", f.ByteSize, "total_bytes", f.TotalBytes, "status", f.Status, "idempotency_key", f.IdempotencyKey,
		"created_at", f.CreatedAt, "updated_at", f.UpdatedAt})
	f.ID = id
	return err
}

// UpdateImport 列を更新してから読み直す。
func (d *DB) UpdateImport(ctx context.Context, db Execer, f *FileImport, set Set) error {
	clause, args := append(set, "updated_at", Now()).clause()
	if _, err := db.ExecContext(ctx, "UPDATE file_imports SET "+clause+" WHERE id = ?", append(args, f.ID)...); err != nil {
		return err
	}
	return db.QueryRowContext(ctx, "SELECT "+importColumns+" FROM file_imports WHERE id = ?", f.ID).Scan(f.fields()...)
}

// FailImport 取り込みを失敗にする。読み込めていない取り込みにも使えるよう、主キーで更新する。
func (d *DB) FailImport(ctx context.Context, id int64, message string) error {
	_, err := d.App.ExecContext(ctx, "UPDATE file_imports SET status = ?, error_message = ? WHERE id = ?", Failed, message, id)
	return err
}

// FinishChunk saveと同じトランザクションで残りの分割数を1減らし、この呼び出しで0になったときだけtrueを返す。
func (d *DB) FinishChunk(ctx context.Context, importID int64, save func(*sql.Tx) error) (last bool, err error) {
	err = InTx(ctx, d.App, func(tx *sql.Tx) error {
		if err := save(tx); err != nil {
			return err
		}
		var remaining int64
		if err := tx.QueryRowContext(ctx, "SELECT remaining_chunks FROM file_imports WHERE id = ? FOR UPDATE", importID).Scan(&remaining); err != nil {
			return err
		}
		if remaining <= 0 {
			return nil
		}
		last = remaining == 1
		_, err := tx.ExecContext(ctx, "UPDATE file_imports SET remaining_chunks = remaining_chunks - 1, updated_at = ? WHERE id = ?", Now(), importID)
		return err
	})
	return last && err == nil, err
}

// Chunk 取り込みを分けた1単位。
type Chunk struct {
	ID, FileImportID, ChunkIndex          int64
	StartRow, EndRow, StartByte, EndByte  *int64
	ByteSize                              int64
	Checksum                              *string
	Status, S3Key                         string
	ProcessedRows, FailedRows, RetryCount int64
	ErrorDetails                          []byte
	CreatedAt, UpdatedAt                  time.Time
	lockVersion                           int64
}

const chunkColumns = "id, file_import_id, chunk_index, start_row, end_row, start_byte, end_byte, byte_size, checksum, status, s3_key, processed_rows, failed_rows, retry_count, error_details, created_at, updated_at, lock_version"

func (c *Chunk) fields() []any {
	return []any{&c.ID, &c.FileImportID, &c.ChunkIndex, &c.StartRow, &c.EndRow, &c.StartByte, &c.EndByte, &c.ByteSize, &c.Checksum, &c.Status, &c.S3Key, &c.ProcessedRows, &c.FailedRows, &c.RetryCount, &c.ErrorDetails, &c.CreatedAt, &c.UpdatedAt, &c.lockVersion}
}

// Done 処理に成功した分割かどうか。行単位の失敗は含んでよい。
func (c *Chunk) Done() bool { return c.Status == Completed || c.Status == CompletedWithErrors }

// Chunk 分割を1件読む。
func (d *DB) Chunk(ctx context.Context, id int64) (*Chunk, error) {
	var c Chunk
	err := d.App.QueryRowContext(ctx, "SELECT "+chunkColumns+" FROM file_import_chunks WHERE id = ?", id).Scan(c.fields()...)
	return &c, err
}

// Chunks 取り込みの分割を順番どおりに返す。statusを渡すとその状態だけに絞る。
func (d *DB) Chunks(ctx context.Context, importID int64, status ...string) ([]*Chunk, error) {
	query, args := "SELECT "+chunkColumns+" FROM file_import_chunks WHERE file_import_id = ?", []any{importID}
	if len(status) > 0 {
		query, args = query+" AND status = ?", append(args, status[0])
	}
	rows, err := d.App.QueryContext(ctx, query+" ORDER BY chunk_index", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []*Chunk{}
	for rows.Next() {
		var c Chunk
		if err := rows.Scan(c.fields()...); err != nil {
			return nil, err
		}
		list = append(list, &c)
	}
	return list, rows.Err()
}

// CreateChunk 未処理の分割を登録する。
func (d *DB) CreateChunk(ctx context.Context, db Execer, c *Chunk) error {
	now := Now()
	var err error
	c.Status = Pending
	c.ID, err = insert(ctx, db, "file_import_chunks", Set{"file_import_id", c.FileImportID, "chunk_index", c.ChunkIndex, "start_row", c.StartRow, "end_row", c.EndRow,
		"start_byte", c.StartByte, "end_byte", c.EndByte, "byte_size", c.ByteSize, "status", c.Status, "s3_key", c.S3Key, "created_at", now, "updated_at", now})
	return err
}

// UpdateChunk 読んだ時点から変わっていなければ更新し、読み直す。変わっていればErrStaleを返す。
func (d *DB) UpdateChunk(ctx context.Context, db Execer, c *Chunk, set Set) error {
	clause, args := append(set, "updated_at", Now(), "lock_version", c.lockVersion+1).clause()
	res, err := db.ExecContext(ctx, "UPDATE file_import_chunks SET "+clause+" WHERE id = ? AND lock_version = ?", append(args, c.ID, c.lockVersion)...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, ErrStale)
	}
	return db.QueryRowContext(ctx, "SELECT "+chunkColumns+" FROM file_import_chunks WHERE id = ?", c.ID).Scan(c.fields()...)
}

// FailChunk 分割を失敗にする。更新の競合中でも必ず記録するため、版の一致は求めない。
func (d *DB) FailChunk(ctx context.Context, id int64, details string, retryCount int64) error {
	_, err := d.App.ExecContext(ctx, "UPDATE file_import_chunks SET status = ?, error_details = ?, retry_count = ?, lock_version = lock_version + 1 WHERE id = ?", Failed, details, retryCount, id)
	return err
}

// ChunkTotals 分割の集計。
type ChunkTotals struct {
	Unfinished, Failed, WithErrors int64
	ProcessedRows, FailedRows      int64
	DoneBytes, FailedBytes         int64
}

// ChunkTotals 取り込みの分割を集計する。
func (d *DB) ChunkTotals(ctx context.Context, importID int64) (t ChunkTotals, err error) {
	err = d.App.QueryRowContext(ctx, `SELECT
		COUNT(CASE WHEN status IN ('pending', 'processing') THEN 1 END), COUNT(CASE WHEN status = 'failed' THEN 1 END),
		COUNT(CASE WHEN status = 'completed_with_errors' THEN 1 END), COALESCE(SUM(processed_rows), 0), COALESCE(SUM(failed_rows), 0),
		COALESCE(SUM(CASE WHEN status IN ('completed', 'completed_with_errors') THEN byte_size END), 0), COALESCE(SUM(CASE WHEN status = 'failed' THEN byte_size END), 0)
		FROM file_import_chunks WHERE file_import_id = ?`, importID).
		Scan(&t.Unfinished, &t.Failed, &t.WithErrors, &t.ProcessedRows, &t.FailedRows, &t.DoneBytes, &t.FailedBytes)
	return t, err
}
