package jobs

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/base64"
	"errors"
	"io"
	"os"

	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/okamyuji/bulk_file_importer_go/internal/audit"
	"github.com/okamyuji/bulk_file_importer_go/internal/importer"
	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

// split 元ファイルを分割し、分割ごとのジョブを積む。
func (r *Runner) split(ctx context.Context, id int64) error {
	err := r.trySplit(ctx, id)
	if err == nil || ctx.Err() != nil {
		return err
	}
	// 状態の更新にも失敗したら、その失敗を返す。
	if err := r.DB.FailImport(ctx, id, publicMessage(err)); err != nil {
		return err
	}
	r.auditFailure(ctx, "file_import.splitting_failed", err)
	return err
}

func (r *Runner) trySplit(ctx context.Context, id int64) error {
	f, err := r.findImport(ctx, id)
	if err != nil {
		return err
	}
	cur := audit.From(ctx)
	cur.FileImportID, cur.UserID = f.ID, f.UserID
	switch f.Status {
	// 停止の猶予内に終わらなかった分割はキューに戻り、splittingのまま再実行される。
	case store.Pending, store.Splitting, store.Failed:
	default:
		return nil
	}
	if err := r.DB.UpdateImport(ctx, r.DB.App, f, store.Set{"status", store.Splitting, "error_message", nil, "s3_prefix", f.Prefix()}); err != nil {
		return err
	}
	r.Log.Event(ctx, "file_import.splitting_started")

	result, err := r.splitSource(ctx, f)
	if err != nil {
		return err
	}
	if err := r.saveChunks(ctx, f, result); err != nil {
		return err
	}
	if err := r.broadcastSplitStarted(ctx, f); err != nil {
		return err
	}
	r.Log.Info(ctx, "[FileImportJob] split_started file_import_id=%d input_kind=%s chunks=%d", f.ID, f.InputKind, f.TotalChunks)

	return r.enqueueChunks(ctx, f)
}

func (r *Runner) splitSource(ctx context.Context, f *store.FileImport) (importer.Split, error) {
	source, err := r.openSource(ctx, f)
	if err != nil {
		return importer.Split{}, err
	}
	defer source.Close()
	switch f.InputKind {
	case importer.KindCSV:
		return importer.SplitCSV(ctx, source, f.Prefix(), r.S3.PutBytes)
	case importer.KindBinary:
		return importer.SplitBinary(ctx, source, f.Prefix(), r.S3.PutBytes)
	}
	return importer.Split{}, unknownKind("input_kind", f.InputKind)
}

func (r *Runner) enqueueChunks(ctx context.Context, f *store.FileImport) error {
	// 分割がなければ、完了処理を起動するジョブもない。
	if f.TotalChunks == 0 {
		return r.enqueue(ctx, finalizer(f.ID))
	}
	chunks, err := r.DB.Chunks(ctx, f.ID)
	if err != nil {
		return err
	}
	list, err := ForChunks(f, chunks)
	if err != nil {
		return err
	}
	return r.enqueue(ctx, list...)
}

func (r *Runner) saveChunks(ctx context.Context, f *store.FileImport, s importer.Split) error {
	set := store.Set{"status", store.Processing, "total_chunks", len(s.Chunks), "remaining_chunks", len(s.Chunks)}
	if f.Binary() {
		set = append(set, "total_bytes", s.Total, "source_checksum", s.Checksum)
	} else {
		set = append(set, "total_rows", s.Total)
	}
	return store.InTx(ctx, r.DB.App, func(tx *sql.Tx) error {
		if err := r.DB.UpdateImport(ctx, tx, f, set); err != nil {
			return err
		}
		for i, c := range s.Chunks {
			row := &store.Chunk{FileImportID: f.ID, ChunkIndex: int64(i), S3Key: c.Key}
			if f.Binary() {
				row.StartByte, row.EndByte, row.ByteSize = &c.Start, &c.End, c.Size
			} else {
				row.StartRow, row.EndRow = &c.Start, &c.End
			}
			if err := r.DB.CreateChunk(ctx, tx, row); err != nil {
				return err
			}
		}
		return nil
	})
}

type tempFile struct{ *os.File }

func (t tempFile) Close() error { return errors.Join(t.File.Close(), os.Remove(t.Name())) }

// openSource 元ファイルを一時ファイルに写し、アップロード時のチェックサムと照合する。
func (r *Runner) openSource(ctx context.Context, f *store.FileImport) (io.ReadCloser, error) {
	blob, err := r.DB.SourceBlob(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	body, err := r.S3.Get(ctx, blob.Key)
	if _, ok := errors.AsType[*types.NoSuchKey](err); ok {
		return nil, rubycompat.Errorf("ActiveStorage::FileNotFoundError", "ActiveStorage::FileNotFoundError")
	}
	if err != nil {
		return nil, err
	}
	defer body.Close()
	file, err := os.CreateTemp("", "bulk-file-importer-")
	if err != nil {
		return nil, err
	}
	temp := tempFile{file}
	digest := md5.New()
	if _, err = io.Copy(io.MultiWriter(file, digest), body); err == nil {
		if base64.StdEncoding.EncodeToString(digest.Sum(nil)) != blob.Checksum {
			err = rubycompat.Errorf("ActiveStorage::IntegrityError", "ActiveStorage::IntegrityError")
		} else {
			_, err = file.Seek(0, io.SeekStart)
		}
	}
	if err != nil {
		return nil, errors.Join(err, temp.Close())
	}
	return temp, nil
}
