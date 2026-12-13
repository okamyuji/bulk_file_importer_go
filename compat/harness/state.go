package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"io"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	_ "github.com/go-sql-driver/mysql"

	"github.com/okamyuji/bulk_file_importer_go/internal/queue"
)

type state struct {
	db, queue, cable *sql.DB
	s3               *s3.Client
	bucket           string
}

func must[T any](v T, err error) T {
	if err != nil {
		log.Fatal(err)
	}
	return v
}

func openState(dsn, name, endpoint, bucket string) *state {
	open := func(suffix string) *sql.DB { return must(sql.Open("mysql", dsn+name+suffix)) }
	return &state{db: open(""), queue: open("_queue"), cable: open("_cable"), bucket: bucket, s3: s3.New(s3.Options{
		Region: "us-east-1", BaseEndpoint: &endpoint, UsePathStyle: true,
		Credentials: credentials.NewStaticCredentialsProvider("test", "test", ""),
	})}
}

var appTables = []string{"active_storage_attachments", "active_storage_variant_records", "active_storage_blobs", "binary_assets", "sales_records", "ledger_entries", "file_import_chunks", "file_imports", "jwt_denylists", "users"}

func (s *state) reset() {
	ctx := context.Background()
	wipe := func(db *sql.DB, tables []string) {
		conn := must(db.Conn(ctx))
		defer conn.Close()
		must(conn.ExecContext(ctx, "SET FOREIGN_KEY_CHECKS=0"))
		for _, t := range tables {
			must(conn.ExecContext(ctx, "TRUNCATE TABLE "+t))
		}
	}
	wipe(s.db, appTables)
	wipe(s.queue, []string{"solid_queue_ready_executions", "solid_queue_claimed_executions", "solid_queue_scheduled_executions", "solid_queue_failed_executions", "solid_queue_jobs"})
	wipe(s.cable, []string{"solid_cable_messages"})
	for _, key := range s.keys() {
		must(s.s3.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key}))
	}
}

func (s *state) deleteObject(key string) {
	must(s.s3.DeleteObject(context.Background(), &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key}))
}

func (s *state) keys() []string {
	var keys []string
	p := s3.NewListObjectsV2Paginator(s.s3, &s3.ListObjectsV2Input{Bucket: &s.bucket})
	for p.HasMorePages() {
		for _, o := range must(p.NextPage(context.Background())).Contents {
			keys = append(keys, *o.Key)
		}
	}
	return keys
}

// waitIdle 未完了のジョブがなくなるまで待つ。最後のジョブが後続を積む前の隙間を避けるため、2回続けて0件を確かめる。
func (s *state) waitIdle() {
	deadline := time.Now().Add(3 * time.Minute)
	for zero := 0; zero < 2; {
		var n int
		if err := s.queue.QueryRow("SELECT COUNT(*) FROM solid_queue_jobs j LEFT JOIN solid_queue_failed_executions f ON f.job_id = j.id WHERE j.finished_at IS NULL AND f.id IS NULL").Scan(&n); err != nil {
			log.Fatal(err)
		}
		if n == 0 {
			zero++
		} else {
			zero = 0
		}
		if time.Now().After(deadline) {
			log.Fatalf("%d jobs did not finish", n)
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func (s *state) markChunkFailed(importID, importStatus string) {
	must(s.db.Exec("UPDATE file_import_chunks SET status='failed', error_details='[{\"fatal\": \"IOError\"}]' WHERE file_import_id=? AND chunk_index=0", importID))
	must(s.db.Exec("UPDATE file_imports SET status=? WHERE id=?", importStatus, importID))
}

var (
	blobKeyRe = regexp.MustCompile(`\b[a-z0-9]{28}\b`)
	jobIDRe   = regexp.MustCompile(`"provider_job_id":(\d+)`)
	bcryptRe  = regexp.MustCompile(`\$2a\$\d\d\$\S{53}`)
)

func (s *state) dump(w io.Writer) {
	for _, t := range appTables {
		dumpTable(w, s.db, t, "ORDER BY id", asIs)
	}
	dumpTable(w, s.queue, "solid_queue_jobs", "WHERE class_name <> '"+queue.CleanupClass+"'", s.skipRecurring)
	fmt.Fprintln(w, "### s3 objects")
	ctx := context.Background()
	var lines []string
	for _, key := range s.keys() {
		o := must(s.s3.GetObject(ctx, &s3.GetObjectInput{Bucket: &s.bucket, Key: &key}))
		var body bytes.Buffer
		must(body.ReadFrom(o.Body))
		o.Body.Close()
		lines = append(lines, fmt.Sprintf("%s %s %d %x disposition=%q meta=%v", blobKeyRe.ReplaceAllString(key, "<blobkey>"),
			aws.ToString(o.ContentType), body.Len(), sha256.Sum256(body.Bytes()), aws.ToString(o.ContentDisposition), o.Metadata))
	}
	slices.Sort(lines)
	fmt.Fprintln(w, strings.Join(lines, "\n"))
}

func asIs(line string) string { return line }

// skipRecurring 定期実行のジョブは時刻しだいで途中に入り、後の番号をずらす。その分を詰める。
func (s *state) skipRecurring(line string) string {
	return jobIDRe.ReplaceAllStringFunc(line, func(m string) string {
		id := must(strconv.Atoi(jobIDRe.FindStringSubmatch(m)[1]))
		var n int
		if err := s.queue.QueryRow("SELECT COUNT(*) FROM solid_queue_jobs WHERE class_name = ? AND id < ?", queue.CleanupClass, id).Scan(&n); err != nil {
			log.Fatal(err)
		}
		return fmt.Sprintf(`"provider_job_id":%d`, id-n)
	})
}

func dumpTable(w io.Writer, db *sql.DB, table, rest string, clean func(string) string) {
	rows := must(db.Query("SELECT * FROM " + table + " " + rest))
	defer rows.Close()
	cols := must(rows.Columns())
	fmt.Fprintf(w, "### table %s\n%s\n", table, strings.Join(cols, "|"))
	var lines []string
	for rows.Next() {
		vals := make([]sql.NullString, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			log.Fatal(err)
		}
		out := make([]string, len(cols))
		for i, v := range vals {
			switch {
			case !v.Valid:
				out[i] = "NULL"
			case cols[i] == "idempotency_key":
				out[i] = fmt.Sprintf("<%d hex>", len(v.String))
			case strings.HasSuffix(cols[i], "_at") || cols[i] == "exp":
				out[i] = regexp.MustCompile(`\d`).ReplaceAllString(v.String, "9")
			// 同時に走る完了処理が連番を消費するため、binary_assetsの番号も実行ごとに変わる。
			case cols[i] == "id" && table == "binary_assets", table == "solid_queue_jobs" && cols[i] == "id", table == "sales_records" && cols[i] == "id", table == "ledger_entries" && cols[i] == "id":
				out[i] = "<id>"
			case cols[i] == "reset_password_token":
				out[i] = fmt.Sprintf("<%d chars>", len(v.String))
			default:
				s := bcryptRe.ReplaceAllLiteralString(v.String, "<bcrypt "+v.String[:min(7, len(v.String))]+">")
				out[i] = normalize(blobKeyRe.ReplaceAllString(s, "<blobkey>"))
			}
		}
		lines = append(lines, clean(strings.Join(out, "|")))
	}
	if table == "sales_records" || table == "ledger_entries" || table == "solid_queue_jobs" {
		slices.Sort(lines)
	}
	if table == "sales_records" {
		// 4,500行の取り込みをそのまま残すと正解ファイルが大きくなるため、全体はハッシュで比べる。
		fmt.Fprintf(w, "%d rows sha256=%x\n", len(lines), sha256.Sum256([]byte(strings.Join(lines, "\n"))))
		lines = slices.DeleteFunc(lines, func(l string) bool { return strings.Contains(l, "メモ") })
	}
	fmt.Fprintln(w, strings.Join(lines, "\n"))
	fmt.Fprintln(w)
}
