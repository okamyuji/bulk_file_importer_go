package jobs

import (
	"context"

	"github.com/okamyuji/bulk_file_importer_go/internal/cable"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

func (r *Runner) broadcastSplitStarted(ctx context.Context, f *store.FileImport) error {
	return cable.Broadcast(ctx, r.DB.Cable, cable.ImportStream(f.ID), struct {
		Event        string `json:"event"`
		FileImportID int64  `json:"file_import_id"`
		InputKind    string `json:"input_kind"`
		TotalRows    int64  `json:"total_rows"`
		TotalBytes   int64  `json:"total_bytes"`
		TotalChunks  int64  `json:"total_chunks"`
	}{"split_started", f.ID, f.InputKind, f.TotalRows, f.TotalBytes, f.TotalChunks})
}

func (r *Runner) broadcastChunkCompleted(ctx context.Context, c *store.Chunk) error {
	return cable.Broadcast(ctx, r.DB.Cable, cable.ImportStream(c.FileImportID), struct {
		Event         string `json:"event"`
		FileImportID  int64  `json:"file_import_id"`
		ChunkID       int64  `json:"chunk_id"`
		ChunkIndex    int64  `json:"chunk_index"`
		Status        string `json:"status"`
		ProcessedRows int64  `json:"processed_rows"`
		FailedRows    int64  `json:"failed_rows"`
		ByteSize      int64  `json:"byte_size"`
	}{"chunk_completed", c.FileImportID, c.ID, c.ChunkIndex, c.Status, c.ProcessedRows, c.FailedRows, c.ByteSize})
}

func (r *Runner) broadcastFinalized(ctx context.Context, f *store.FileImport) error {
	return cable.Broadcast(ctx, r.DB.Cable, cable.ImportStream(f.ID), struct {
		Event          string `json:"event"`
		FileImportID   int64  `json:"file_import_id"`
		Status         string `json:"status"`
		ProcessedRows  int64  `json:"processed_rows"`
		FailedRows     int64  `json:"failed_rows"`
		ProcessedBytes int64  `json:"processed_bytes"`
		FailedBytes    int64  `json:"failed_bytes"`
	}{"import_finalized", f.ID, f.Status, f.ProcessedRows, f.FailedRows, f.ProcessedBytes, f.FailedBytes})
}
