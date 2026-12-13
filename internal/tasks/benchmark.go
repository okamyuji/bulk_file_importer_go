package tasks

import (
	"bufio"
	"cmp"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/okamyuji/bulk_file_importer_go/internal/config"
	"github.com/okamyuji/bulk_file_importer_go/internal/importer"
	"github.com/okamyuji/bulk_file_importer_go/internal/jobs"
	"github.com/okamyuji/bulk_file_importer_go/internal/queue"
	"github.com/okamyuji/bulk_file_importer_go/internal/storage"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

const (
	benchmarkEmail = "bench@example.com"
	defaultRows    = "100000"
)

// inline ジョブをその場で順に実行し、積まれた回数を数える。
type inline struct {
	runner                       *jobs.Runner
	legacy                       bool
	bulk, chunkSingle, finalizer int
}

func (q *inline) enqueue(ctx context.Context, list ...*queue.Job) error {
	if list[0].Class == "CsvChunkJob" {
		if q.legacy {
			q.chunkSingle += len(list)
		} else {
			q.bulk++
		}
	}
	for _, j := range list {
		if j.Class == "FileImportFinalizerJob" {
			q.finalizer++
		}
		before := q.finalizer
		j.Executions++
		if err := q.runner.Handle(ctx, j); err != nil {
			return err
		}
		// 分割ごとに完了処理を呼んでいた頃の設計を再現する。
		if q.legacy && j.Class == "CsvChunkJob" && q.finalizer == before {
			q.finalizer++
			importID, err := q.importOf(ctx, j)
			if err != nil {
				return err
			}
			if err := q.runner.Handle(ctx, queue.NewJob("FileImportFinalizerJob", "file_import", importID)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (q *inline) importOf(ctx context.Context, j *queue.Job) (int64, error) {
	id, err := j.ID()
	if err != nil {
		return 0, err
	}
	c, err := q.runner.DB.Chunk(ctx, id)
	return c.FileImportID, err
}

// Benchmark 指定した行数のCSVを作り、分割から完了処理までの時間を測る。
func Benchmark(ctx context.Context, w io.Writer, c config.Config, runner *jobs.Runner, count string, legacy bool) error {
	rows, err := strconv.Atoi(cmp.Or(count, defaultRows))
	if err != nil || rows < 0 {
		return fmt.Errorf("invalid value for rows: %q", count)
	}
	if c.Production {
		return errors.New("RAILS_ENV=production: only run benchmarks in development/test")
	}
	user, err := benchmarkUser(ctx, runner.DB)
	if err != nil {
		return err
	}
	f, err := prepareImport(ctx, c, runner, user, rows)
	if err != nil {
		return err
	}

	q := &inline{runner: runner, legacy: legacy}
	runner.Enqueue = q.enqueue
	before := residentMB(ctx)
	began := time.Now()
	if err := runner.Handle(ctx, jobs.Import(f.ID)); err != nil {
		return err
	}
	elapsed := time.Since(began).Seconds()
	after := residentMB(ctx)
	if f, err = runner.DB.Import(ctx, f.ID); err != nil {
		return err
	}
	mode := "current"
	if legacy {
		mode = "legacy"
	}
	_, err = fmt.Fprintf(w, `
=== CSV import benchmark ===
mode                       : %s
rows                       : %d
total_chunks               : %d
elapsed (seconds)          : %s
throughput (rows/sec)      : %.0f
rss before / after MB      : %d / %d (delta +%d)
ActiveJob.perform_all_later: %d
CsvChunkJob.perform_later  : %d
finalizer enqueues         : %d
final status               : %s
processed / failed         : %d / %d
`, mode, rows, f.TotalChunks, strconv.FormatFloat(math.Round(elapsed*100)/100, 'f', -1, 64), float64(rows)/elapsed, before, after, after-before,
		q.bulk, q.chunkSingle, q.finalizer, f.Status, f.ProcessedRows, f.FailedRows)
	return err
}

func benchmarkUser(ctx context.Context, db *store.DB) (store.User, error) {
	user, err := db.UserByEmail(ctx, benchmarkEmail)
	if !errors.Is(err, store.ErrNotFound) {
		return user, err
	}
	// 計測用の利用者ではログインしないため、使い捨てのパスワードにする。
	hash, err := bcrypt.GenerateFromPassword([]byte(rand.Text()), bcrypt.DefaultCost)
	if err != nil {
		return user, err
	}
	return db.CreateUser(ctx, store.User{Email: benchmarkEmail, Name: "bench", EncryptedPassword: string(hash)})
}

// prepareImport 合成したCSVをS3に置き、取り込みを登録する。
func prepareImport(ctx context.Context, c config.Config, runner *jobs.Runner, user store.User, rows int) (*store.FileImport, error) {
	file, err := os.CreateTemp("", "bench-")
	if err != nil {
		return nil, err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	digest := md5.New()
	buffered := bufio.NewWriter(io.MultiWriter(file, digest))
	writeRows(buffered, rows)
	if err := buffered.Flush(); err != nil {
		return nil, err
	}
	size, err := file.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}

	contentType, token := "text/csv", strings.ToLower(rand.Text())
	name := fmt.Sprintf("bench_%d.csv", rows)
	f := &store.FileImport{UserID: user.ID, FileName: name, InputKind: importer.KindCSV, TargetKind: importer.SalesRecord, ContentType: &contentType, Status: store.Pending,
		IdempotencyKey: fmt.Sprintf("bench-%d-%d-%s", rows, time.Now().UnixMicro(), token[:8])}
	if err := runner.DB.CreateImport(ctx, f); err != nil {
		return nil, err
	}
	blob := &store.Blob{Key: "bench" + token[:23], Filename: name, ContentType: contentType, Metadata: `{"identified":true,"analyzed":true}`,
		ServiceName: c.StorageService, ByteSize: size, Checksum: base64.StdEncoding.EncodeToString(digest.Sum(nil))}
	if err := runner.DB.AttachSource(ctx, f.ID, blob); err != nil {
		return nil, err
	}
	return f, runner.S3.Put(ctx, blob.Key, file, storage.Object{ContentType: contentType, MD5: blob.Checksum})
}

func writeRows(w io.Writer, rows int) {
	fmt.Fprintln(w, strings.Join(importer.ExpectedHeaders(importer.SalesRecord), ","))
	base := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	for i := range rows {
		quantity, price := i%9+1, 100+i%50
		fmt.Fprintf(w, "%s,C%05d,P%05d,%d,%d.00,%d.00,row%d\n", base.AddDate(0, 0, i%365).Format(time.DateOnly), i%1000, i%200, quantity, price, quantity*price, i)
	}
}

// residentMB 物理メモリの使用量。取得できなければ0を返す。
func residentMB(ctx context.Context) int {
	if status, err := os.ReadFile("/proc/self/status"); err == nil {
		_, rest, _ := strings.Cut(string(status), "VmRSS:")
		return kilobytes(rest)
	}
	out, _ := exec.CommandContext(ctx, "ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())).Output()
	return kilobytes(string(out))
}

func kilobytes(s string) int {
	if f := strings.Fields(s); len(f) > 0 {
		n, _ := strconv.Atoi(f[0])
		return int(math.Round(float64(n) / 1024))
	}
	return 0
}
