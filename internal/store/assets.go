package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/go-sql-driver/mysql"

	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
)

// Blob S3に保存した元ファイルの記録。
type Blob struct {
	ID                              int64
	Key, Filename, ContentType      string
	Metadata, ServiceName, Checksum string
	ByteSize                        int64
}

// AttachSource 元ファイルの記録を取り込みに結び付ける。
func (d *DB) AttachSource(ctx context.Context, importID int64, b *Blob) error {
	return InTx(ctx, d.App, func(tx *sql.Tx) error {
		now := Now()
		var err error
		if b.ID, err = insert(ctx, tx, "active_storage_blobs", Set{"key", b.Key, "filename", b.Filename, "content_type", b.ContentType, "metadata", b.Metadata,
			"service_name", b.ServiceName, "byte_size", b.ByteSize, "checksum", b.Checksum, "created_at", now}); err != nil {
			return err
		}
		_, err = insert(ctx, tx, "active_storage_attachments", Set{"name", "source_file", "record_type", "FileImport", "record_id", importID, "blob_id", b.ID, "created_at", now})
		return err
	})
}

// SourceBlob 取り込みの元ファイルの記録を返す。
func (d *DB) SourceBlob(ctx context.Context, importID int64) (Blob, error) {
	return d.blob(ctx, "id = (SELECT blob_id FROM active_storage_attachments WHERE record_type = 'FileImport' AND name = 'source_file' AND record_id = ?)", importID)
}

// BlobByID 主キーで探す。
func (d *DB) BlobByID(ctx context.Context, id int64) (Blob, error) { return d.blob(ctx, "id = ?", id) }

func (d *DB) blob(ctx context.Context, where string, arg any) (Blob, error) {
	var b Blob
	err := d.App.QueryRowContext(ctx, "SELECT id, `key`, filename, COALESCE(content_type, ''), COALESCE(metadata, ''), service_name, byte_size, COALESCE(checksum, '') FROM active_storage_blobs WHERE "+where, arg).
		Scan(&b.ID, &b.Key, &b.Filename, &b.ContentType, &b.Metadata, &b.ServiceName, &b.ByteSize, &b.Checksum)
	return b, err
}

// UpdateBlobMetadata 解析結果を保存する。
func (d *DB) UpdateBlobMetadata(ctx context.Context, id int64, metadata string) error {
	_, err := d.App.ExecContext(ctx, "UPDATE active_storage_blobs SET metadata = ? WHERE id = ?", metadata, id)
	return err
}

// SaveBinaryAsset 取り込みの成果物を登録する。登録済みなら更新する。
func (d *DB) SaveBinaryAsset(ctx context.Context, f *FileImport, set Set) error {
	var id int64
	err := d.App.QueryRowContext(ctx, "SELECT id FROM binary_assets WHERE idempotency_key = ?", f.IdempotencyKey).Scan(&id)
	now := Now()
	if errors.Is(err, sql.ErrNoRows) {
		_, err = insert(ctx, d.App, "binary_assets", append(set[:len(set):len(set)], "file_import_id", f.ID, "idempotency_key", f.IdempotencyKey, "created_at", now, "updated_at", now))
		// 同時に動いた別の完了処理が先に登録した場合は、その行を更新する。
		if !IsDuplicate(err) {
			return err
		}
	} else if err != nil {
		return err
	}
	clause, args := append(set[:len(set):len(set)], "updated_at", now).clause()
	_, err = d.App.ExecContext(ctx, "UPDATE binary_assets SET "+clause+" WHERE idempotency_key = ?", append(args, f.IdempotencyKey)...)
	return err
}

// BinaryAssetStatus 成果物の状態。登録前なら空を返す。
func (d *DB) BinaryAssetStatus(ctx context.Context, importID int64) (string, error) {
	var s string
	err := d.App.QueryRowContext(ctx, "SELECT status FROM binary_assets WHERE file_import_id = ? LIMIT 1", importID).Scan(&s)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return s, err
}

const rangeError = "ActiveModel::RangeError"

// Rejected 値が原因でDBに書けなかったことを返す。接続の失敗は含まない。
func Rejected(err error) bool {
	if _, ok := errors.AsType[*mysql.MySQLError](err); ok {
		return true
	}
	e, ok := errors.AsType[*rubycompat.Error](err)
	return ok && e.Class == rangeError
}

// UpsertRows 冪等キーが同じ行を上書きしながらまとめて書き込む。
func (d *DB) UpsertRows(ctx context.Context, table string, columns []string, rows [][]any) error {
	quoted := make([]string, len(columns))
	updates := make([]string, len(columns))
	for i, c := range columns {
		quoted[i] = "`" + c + "`"
		updates[i] = fmt.Sprintf("`%s`=`new_rows`.`%s`", c, c)
	}
	var args []any
	tuples := make([]string, len(rows))
	for i, r := range rows {
		values := make([]string, len(r))
		for k, v := range r {
			values[k] = "?"
			switch n := v.(type) {
			case *big.Int:
				if !n.IsInt64() || n.Int64() != int64(int32(n.Int64())) {
					return rubycompat.Errorf(rangeError, "%s is out of range for ActiveModel::Type::Integer with limit 4 bytes", n)
				}
				v = n.Int64()
			case rubycompat.Decimal:
				v = n.String()
				// 移植元は非数と無限大を引用符なしでSQLに書くため、DBは列名として拒む。
				if !n.IsFinite() {
					values[k] = n.String()
					continue
				}
			}
			args = append(args, v)
		}
		tuples[i] = "(" + strings.Join(values, ", ") + ")"
	}
	_, err := d.App.ExecContext(ctx, "INSERT INTO `"+table+"` ("+strings.Join(quoted, ", ")+") VALUES "+strings.Join(tuples, ", ")+
		" AS `new_rows` ON DUPLICATE KEY UPDATE "+strings.Join(updates, ", "), args...)
	return err
}
