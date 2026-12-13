package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/okamyuji/bulk_file_importer_go/internal/audit"
	"github.com/okamyuji/bulk_file_importer_go/internal/cable"
	"github.com/okamyuji/bulk_file_importer_go/internal/config"
	"github.com/okamyuji/bulk_file_importer_go/internal/jobs"
	"github.com/okamyuji/bulk_file_importer_go/internal/queue"
	"github.com/okamyuji/bulk_file_importer_go/internal/storage"
	"github.com/okamyuji/bulk_file_importer_go/internal/storetest"
	"github.com/okamyuji/bulk_file_importer_go/internal/web"
)

// TestReplayMatchesRuby Ruby版から採った正解と、応答、通知、DB、S3のすべてを比べる。
func TestReplayMatchesRuby(t *testing.T) {
	endpoint := os.Getenv("TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("TEST_S3_ENDPOINT is not set")
	}
	db, testConfig := storetest.Open(t)
	bucket := strings.ReplaceAll(testConfig.DatabaseName, "_", "-")
	t.Setenv("SECRET_KEY_BASE", rand.Text())
	env := map[string]string{
		"RAILS_ENV": "production", "FRONTEND_ORIGIN": "http://localhost:5173", "S3_BUCKET": bucket, "S3_ENDPOINT": endpoint,
		"DATABASE_NAME": testConfig.DatabaseName, "SECRET_KEY_BASE": os.Getenv("SECRET_KEY_BASE"), "JOB_CONCURRENCY": "1",
	}
	root := t.TempDir()
	c, err := config.Load(func(k string) (string, bool) { v, ok := env[k]; return v, ok }, root)
	if err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"../../public", "../../frontend/public"} {
		if err := os.CopyFS(c.PublicDir, os.DirFS(dir)); err != nil {
			t.Fatal(err)
		}
	}
	index, err := os.ReadFile("../golden/index.html")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.PublicDir, "index.html"), index, 0o600); err != nil {
		t.Fatal(err)
	}

	files, err := storage.New(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	st := openState("root:"+testConfig.DBPassword+"@tcp("+testConfig.DBAddr+")/", c.DatabaseName, endpoint, bucket)
	if _, err := st.s3.CreateBucket(t.Context(), &s3.CreateBucketInput{Bucket: &bucket}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, key := range st.keys() {
			st.deleteObject(key)
		}
		if _, err := st.s3.DeleteBucket(context.Background(), &s3.DeleteBucketInput{Bucket: &bucket}); err != nil {
			t.Error(err)
		}
		for _, pool := range []io.Closer{st.db, st.queue, st.cable} {
			pool.Close()
		}
	})

	runner := &jobs.Runner{DB: db, S3: files, Log: audit.New(io.Discard, "info")}
	hub := &cable.Hub{DB: db.Cable, Log: runner.Log}
	worker := &queue.Worker{DB: db.Queue, Threads: 3, Handle: runner.Handle, Log: runner.Log, Recurring: true, ShutdownTimeout: 5 * time.Second}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	listener.Close()

	ctx, stop := context.WithCancel(t.Context())
	var running sync.WaitGroup
	running.Go(func() { hub.Run(ctx) })
	running.Go(func() {
		if err := worker.Run(ctx); err != nil {
			t.Error(err)
		}
	})
	running.Go(func() {
		if err := web.New(c, runner, hub).Serve(ctx, addr); err != nil && !errors.Is(err, http.ErrServerClosed) {
			t.Error(err)
		}
	})
	defer running.Wait()
	defer stop()
	for range 50 {
		if conn, err := net.Dial("tcp", addr); err == nil {
			conn.Close()
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	var got bytes.Buffer
	run(&got, "http://"+addr, st, c.JWTSecret)
	want, err := os.ReadFile("../golden/app.golden")
	if err != nil {
		t.Fatal(err)
	}
	compare(t, strings.Split(string(want), "\n"), strings.Split(got.String(), "\n"))
}

func compare(t *testing.T, want, got []string) {
	t.Helper()
	if slices.Equal(want, got) {
		return
	}
	section, shown := "", 0
	for i := range min(len(want), len(got)) {
		if strings.HasPrefix(want[i], "### ") {
			section = want[i]
		}
		if want[i] != got[i] {
			t.Errorf("%s (line %d)\nruby %.400s\ngo   %.400s", section, i+1, want[i], got[i])
			if shown++; shown == 10 {
				break
			}
		}
	}
	t.Errorf("ruby %d lines, go %d lines", len(want), len(got))
}
