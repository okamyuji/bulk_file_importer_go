package jobs

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/okamyuji/bulk_file_importer_go/internal/audit"
	"github.com/okamyuji/bulk_file_importer_go/internal/queue"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
	"github.com/okamyuji/bulk_file_importer_go/internal/storetest"
)

func newChunk(t *testing.T, r *Runner, remaining int64) (*store.FileImport, *store.Chunk) {
	t.Helper()
	ctx := t.Context()
	user, err := r.DB.CreateUser(ctx, store.User{Email: "a@example.com", Name: "a", EncryptedPassword: "x"})
	if err != nil {
		t.Fatal(err)
	}
	f := &store.FileImport{UserID: user.ID, FileName: "a.csv", InputKind: "csv", TargetKind: "sales_record", Status: store.Pending, IdempotencyKey: "k"}
	if err := r.DB.CreateImport(ctx, f); err != nil {
		t.Fatal(err)
	}
	if err := r.DB.UpdateImport(ctx, r.DB.App, f, store.Set{"status", store.Processing, "total_chunks", 2, "remaining_chunks", remaining}); err != nil {
		t.Fatal(err)
	}
	c := &store.Chunk{FileImportID: f.ID, S3Key: "chunk"}
	if err := r.DB.CreateChunk(ctx, r.DB.App, c); err != nil {
		t.Fatal(err)
	}
	return f, c
}

func newRunner(t *testing.T) (*Runner, *int) {
	db, _ := storetest.Open(t)
	enqueued := new(int)
	return &Runner{DB: db, Log: audit.New(io.Discard, "info"), Enqueue: func(context.Context, ...*queue.Job) error {
		*enqueued++
		return nil
	}}, enqueued
}

func TestRedeliveredChunkEnqueuesTheFinalizerOnlyWhenItIsMissing(t *testing.T) {
	for _, tt := range []struct {
		name      string
		remaining int64
		status    string
		want      int
	}{
		{"finalizer was never enqueued", 0, store.Processing, 1},
		{"other chunks remain", 1, store.Processing, 0},
		{"import is already finalized", 0, store.Completed, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, enqueued := newRunner(t)
			f, c := newChunk(t, r, tt.remaining)
			if err := r.DB.UpdateImport(t.Context(), r.DB.App, f, store.Set{"status", tt.status}); err != nil {
				t.Fatal(err)
			}
			if err := r.DB.UpdateChunk(t.Context(), r.DB.App, c, store.Set{"status", store.Completed}); err != nil {
				t.Fatal(err)
			}

			if err := r.dispatch(t.Context(), queue.NewJob(csvClass, "default", c.ID)); err != nil {
				t.Fatal(err)
			}
			if *enqueued != tt.want {
				t.Errorf("enqueued %d finalizers, want %d", *enqueued, tt.want)
			}
		})
	}
}

func TestFailureAfterSavingRowsDoesNotMarkTheChunkFailed(t *testing.T) {
	r, _ := newRunner(t)
	f, c := newChunk(t, r, 1)
	down := errors.New("queue is down")
	r.Enqueue = func(context.Context, ...*queue.Job) error { return down }

	err := r.chunk(t.Context(), queue.NewJob(csvClass, "default", c.ID), c.ID, func(ctx context.Context, c *store.Chunk) error {
		return r.saveRows(ctx, f, c, 3, nil)
	})

	if !errors.Is(err, down) {
		t.Errorf("err = %v, want %v", err, down)
	}
	if c, err = r.DB.Chunk(t.Context(), c.ID); err != nil || c.Status != store.Completed || c.ProcessedRows != 3 || c.RetryCount != 0 {
		t.Errorf("chunk = %+v, %v", c, err)
	}
	if f, err = r.DB.Import(t.Context(), f.ID); err != nil || f.RemainingChunks != 0 {
		t.Errorf("import = %+v, %v", f, err)
	}
}

func TestRowsAreNotSavedUnlessTheImportIsCountedDown(t *testing.T) {
	r, _ := newRunner(t)
	f, c := newChunk(t, r, 1)

	if err := r.saveRows(t.Context(), &store.FileImport{ID: f.ID + 1}, c, 3, nil); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want %v", err, store.ErrNotFound)
	}
	if c, err := r.DB.Chunk(t.Context(), c.ID); err != nil || c.Status != store.Pending {
		t.Errorf("chunk = %+v, %v", c, err)
	}
}

func TestSplittingFailureStoresOnlyTheErrorClass(t *testing.T) {
	r, _ := newRunner(t)
	f, _ := newChunk(t, r, 1)
	if err := r.DB.UpdateImport(t.Context(), r.DB.App, f, store.Set{"status", store.Pending}); err != nil {
		t.Fatal(err)
	}

	err := r.split(t.Context(), f.ID)

	if err == nil {
		t.Fatal("split succeeded without a source file")
	}
	if f, err := r.DB.Import(t.Context(), f.ID); err != nil || f.Status != store.Failed || text(f.ErrorMessage) != "ActiveRecord::RecordNotFound" {
		t.Errorf("import = %s %q, %v", f.Status, text(f.ErrorMessage), err)
	}
}
