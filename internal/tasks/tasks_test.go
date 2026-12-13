package tasks_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/okamyuji/bulk_file_importer_go/internal/audit"
	"github.com/okamyuji/bulk_file_importer_go/internal/config"
	"github.com/okamyuji/bulk_file_importer_go/internal/jobs"
	"github.com/okamyuji/bulk_file_importer_go/internal/storage"
	"github.com/okamyuji/bulk_file_importer_go/internal/storetest"
	"github.com/okamyuji/bulk_file_importer_go/internal/tasks"
)

func TestGrantAppUserAllowsOnlyReadsAndWrites(t *testing.T) {
	db, c := storetest.Open(t)
	ctx := t.Context()
	name := "t_" + strings.ToLower(rand.Text())[:12]
	t.Cleanup(func() { db.App.Exec("DROP USER IF EXISTS ?@'%'", name) })
	for range 2 {
		var out bytes.Buffer
		if err := tasks.GrantAppUser(ctx, &out, c, db.App, name, rand.Text()); err != nil {
			t.Fatal(err)
		}
		d := c.DatabaseName
		if want := fmt.Sprintf("Granted SELECT, INSERT, UPDATE, DELETE on %s, %s_cache, %s_queue, %s_cable\n", d, d, d, d); out.String() != want {
			t.Errorf("output = %q, want %q", out.String(), want)
		}
	}
	rows, err := db.App.Query("SHOW GRANTS FOR ?@'%'", name)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	grants := 0
	for rows.Next() {
		var g string
		if err := rows.Scan(&g); err != nil {
			t.Fatal(err)
		}
		if strings.HasPrefix(g, "GRANT USAGE") {
			continue
		}
		grants++
		if !strings.HasPrefix(g, "GRANT SELECT, INSERT, UPDATE, DELETE ON `bfi\\_test\\_") {
			t.Errorf("grant = %s", g)
		}
	}
	if grants != 4 {
		t.Errorf("grants = %d", grants)
	}
}

func TestGrantAppUserRejectsBadInputWithoutLeakingThePassword(t *testing.T) {
	db, c := storetest.Open(t)
	password := rand.Text()
	for _, tc := range []struct{ user, password, want string }{
		{" ", password, "DATABASE_APP_USERNAME is not set"},
		{"app", "", "DATABASE_APP_PASSWORD is not set"},
		{"root", password, "DATABASE_APP_USERNAME must differ from the connecting user"},
		{strings.Repeat("x", 40), password, "Mysql2::Error: String '" + strings.Repeat("x", 40) + "' is too long for user name (should be no longer than 32)"},
		{password + password, password, "Mysql2::Error: String '[FILTERED][FILTERED]' is too long for user name (should be no longer than 32)"},
	} {
		err := tasks.GrantAppUser(t.Context(), io.Discard, c, db.App, tc.user, tc.password)
		if err == nil || err.Error() != tc.want {
			t.Errorf("err = %v, want %s", err, tc.want)
		}
	}
}

func TestBenchmarkCountsEnqueuedJobs(t *testing.T) {
	endpoint := os.Getenv("TEST_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("TEST_S3_ENDPOINT is not set")
	}
	db, c := storetest.Open(t)
	c.S3Endpoint, c.S3Region, c.S3Bucket, c.StorageService = endpoint, "us-east-1", strings.ReplaceAll(c.DatabaseName, "_", "-"), "amazon"
	files, err := storage.New(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files.Client.CreateBucket(t.Context(), &s3.CreateBucketInput{Bucket: &c.S3Bucket}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { emptyBucket(t, files) })
	for _, tc := range []struct {
		legacy bool
		want   []string
	}{
		{false, []string{"current", "4500", "3", "1", "0", "1", "completed", "4500 / 0"}},
		{true, []string{"legacy", "4500", "3", "0", "3", "3", "completed", "4500 / 0"}},
	} {
		var out bytes.Buffer
		runner := &jobs.Runner{DB: db, S3: files, Log: audit.New(io.Discard, "info")}
		if err := tasks.Benchmark(t.Context(), &out, c, runner, "4500", tc.legacy); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, m := range regexp.MustCompile(`(?m)^(mode|rows|total_chunks|ActiveJob\S+|CsvChunk\S+|finalizer enqueues|final status|processed / failed) *: (.*)$`).FindAllStringSubmatch(out.String(), -1) {
			got = append(got, m[2])
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("report = %v, want %v\n%s", got, tc.want, out.String())
		}
	}
}

func emptyBucket(t *testing.T, files *storage.Store) {
	ctx := context.Background()
	list, err := files.Client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: &files.Bucket})
	if err != nil {
		t.Error(err)
		return
	}
	for _, o := range list.Contents {
		files.Client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &files.Bucket, Key: o.Key})
	}
	if _, err := files.Client.DeleteBucket(ctx, &s3.DeleteBucketInput{Bucket: &files.Bucket}); err != nil {
		t.Error(err)
	}
}

func TestBenchmarkRejectsProductionAndBadRows(t *testing.T) {
	for _, tc := range []struct {
		rows       string
		production bool
		want       string
	}{
		{"10", true, "RAILS_ENV=production: only run benchmarks in development/test"},
		{"ten", false, `invalid value for rows: "ten"`},
		{"-1", false, `invalid value for rows: "-1"`},
	} {
		err := tasks.Benchmark(t.Context(), io.Discard, config.Config{Production: tc.production}, &jobs.Runner{}, tc.rows, false)
		if err == nil || err.Error() != tc.want {
			t.Errorf("err = %v, want %s", err, tc.want)
		}
	}
}
