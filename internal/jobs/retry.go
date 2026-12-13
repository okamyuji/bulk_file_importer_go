package jobs

import (
	"context"
	"database/sql"

	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

// Retry 終わった取り込みの失敗した分割だけをやり直し、その件数を返す。
func (r *Runner) Retry(ctx context.Context, f *store.FileImport) (int, error) {
	if !f.Finished() {
		return 0, nil
	}
	failed, err := r.DB.Chunks(ctx, f.ID, store.Failed)
	if err != nil || len(failed) == 0 {
		return 0, err
	}
	err = store.InTx(ctx, r.DB.App, func(tx *sql.Tx) error {
		if err := r.DB.UpdateImport(ctx, tx, f, store.Set{"status", store.Processing, "error_message", nil, "remaining_chunks", f.RemainingChunks + int64(len(failed))}); err != nil {
			return err
		}
		for _, c := range failed {
			if err := r.DB.UpdateChunk(ctx, tx, c, store.Set{"status", store.Pending, "retry_count", c.RetryCount + 1, "error_details", nil}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	list, err := ForChunks(f, failed)
	if err != nil {
		return 0, err
	}
	return len(failed), r.enqueue(ctx, list...)
}
