package jobs

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/okamyuji/bulk_file_importer_go/internal/audit"
	"github.com/okamyuji/bulk_file_importer_go/internal/marcel"
	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
	"github.com/okamyuji/bulk_file_importer_go/internal/storage"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

// finalize 全分割が終わっていれば、取り込みの最終状態を決める。
func (r *Runner) finalize(ctx context.Context, id int64) error {
	f, err := r.findImport(ctx, id)
	if err != nil {
		return err
	}
	totals, err := r.DB.ChunkTotals(ctx, id)
	if err != nil || totals.Unfinished > 0 {
		return err
	}
	cur := audit.From(ctx)
	cur.FileImportID, cur.UserID = f.ID, f.UserID
	if f.Binary() {
		err = r.finalizeBinary(ctx, f, totals)
	} else {
		err = r.finalizeRows(ctx, f, totals)
	}
	if err != nil {
		return err
	}
	return r.broadcastFinalized(ctx, f)
}

func (r *Runner) finalizeRows(ctx context.Context, f *store.FileImport, t store.ChunkTotals) error {
	status := store.Completed
	switch {
	case t.Failed > 0 && t.ProcessedRows == 0:
		status = store.Failed
	case t.Failed > 0:
		status = store.PartiallyFailed
	case t.WithErrors > 0:
		status = store.CompletedWithErrors
	}
	if err := r.DB.UpdateImport(ctx, r.DB.App, f, store.Set{"status", status, "processed_rows", t.ProcessedRows, "failed_rows", t.FailedRows}); err != nil {
		return err
	}
	r.Log.Event(ctx, "file_import.finalized", "status", status, "total_rows", f.TotalRows, "processed_rows", t.ProcessedRows, "failed_rows", t.FailedRows, "failed_chunks", t.Failed)
	return nil
}

func (r *Runner) finalizeBinary(ctx context.Context, f *store.FileImport, t store.ChunkTotals) error {
	if f.Status == store.Completed {
		if status, err := r.DB.BinaryAssetStatus(ctx, f.ID); err != nil || status == store.Completed {
			return err
		}
	}
	status := store.Completed
	set := store.Set{"processed_bytes", t.DoneBytes, "failed_bytes", t.FailedBytes}
	if t.Failed > 0 {
		status = store.PartiallyFailed
		if t.DoneBytes == 0 {
			status = store.Failed
		}
	} else {
		key, checksum, err := r.reassemble(ctx, f)
		if err != nil {
			if ctx.Err() != nil {
				return err
			}
			if err := r.DB.UpdateImport(ctx, r.DB.App, f, store.Set{"status", store.Failed, "error_message", publicMessage(err)}); err != nil {
				return err
			}
			if err := r.saveAsset(ctx, f, store.Failed); err != nil {
				return err
			}
			r.auditFailure(ctx, "binary_import.reassemble_failed", err)
			return err
		}
		set = append(set, "reassembled_s3_key", key, "reassembled_checksum", checksum)
	}
	if err := r.DB.UpdateImport(ctx, r.DB.App, f, append(set, "status", status)); err != nil {
		return err
	}
	if err := r.saveAsset(ctx, f, status); err != nil {
		return err
	}
	r.Log.Event(ctx, "binary_import.finalized", "status", status, "total_bytes", f.TotalBytes, "processed_bytes", f.ProcessedBytes, "failed_bytes", f.FailedBytes, "failed_chunks", t.Failed)
	return nil
}

func text(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (r *Runner) saveAsset(ctx context.Context, f *store.FileImport, status string) error {
	checksum := cmp.Or(text(f.SourceChecksum), text(f.ReassembledChecksum))
	if checksum == "" {
		return rubycompat.ArgumentErrorf("missing binary checksum")
	}
	contentType := marcel.Binary
	if f.ContentType != nil {
		contentType = *f.ContentType
	}
	return r.DB.SaveBinaryAsset(ctx, f, store.Set{"file_name", f.FileName, "content_type", contentType, "byte_size", f.ByteSize, "checksum", checksum,
		"reassembled_s3_key", f.ReassembledS3Key, "reassembled_checksum", f.ReassembledChecksum, "status", status, "metadata", jsonText(map[string]string{"input_kind": f.InputKind})})
}

// reassemble 分割の並びとチェックサムを確かめ、S3の中でつなげる。
func (r *Runner) reassemble(ctx context.Context, f *store.FileImport) (key, checksum string, err error) {
	chunks, err := r.DB.Chunks(ctx, f.ID)
	if err != nil {
		return "", "", err
	}
	if err := checkSequence(chunks, f.TotalChunks); err != nil {
		return "", "", err
	}
	digest := sha256.New()
	var sources []string
	for _, c := range chunks {
		n, err := r.copyObject(ctx, digest, c.S3Key)
		if err != nil {
			return "", "", err
		}
		if n != c.ByteSize {
			return "", "", rubycompat.Errorf("IOError", "chunk %d byte size mismatch", c.ID)
		}
		sources = append(sources, c.S3Key)
	}
	checksum = hex.EncodeToString(digest.Sum(nil))
	switch text(f.SourceChecksum) {
	case "":
		return "", "", rubycompat.Errorf("BinaryFileReassembler::MissingSourceChecksum", "missing source checksum")
	case checksum:
	default:
		return "", "", rubycompat.Errorf("BinaryFileReassembler::ChecksumMismatch", "reassembled checksum mismatch")
	}
	key = fmt.Sprintf("%s/reassembled/reassembled-%d.bin", f.Prefix(), f.ID)
	return key, checksum, r.S3.Compose(ctx, sources, key, storage.Object{ContentType: text(f.ContentType), Metadata: map[string]string{"original_filename": f.FileName}})
}

func checkSequence(chunks []*store.Chunk, total int64) error {
	if len(chunks) == 0 {
		return rubycompat.ArgumentErrorf("no chunks to reassemble")
	}
	for _, c := range chunks {
		if !c.Done() {
			return rubycompat.ArgumentErrorf("chunks are not complete")
		}
	}
	if int64(len(chunks)) != total {
		return rubycompat.ArgumentErrorf("expected %d chunks but found %d", total, len(chunks))
	}
	for i, c := range chunks {
		if c.ChunkIndex != int64(i) {
			return rubycompat.ArgumentErrorf("chunk indices are not contiguous")
		}
	}
	var next int64
	for _, c := range chunks {
		if c.StartByte == nil || c.EndByte == nil || *c.StartByte != next || *c.EndByte != next+c.ByteSize-1 {
			return rubycompat.ArgumentErrorf("chunk byte ranges are not contiguous")
		}
		next += c.ByteSize
	}
	return nil
}
