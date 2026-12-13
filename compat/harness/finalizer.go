package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

// runFinalizer 分割や取り込みの行を書き換えてから完了処理を積み、結果の行と例外を書き出す。
func runFinalizer(c *client, st *state) {
	const path = "/api/v1/file_imports"
	upload := func(name string, parts ...part) string {
		id := c.upload(name, c.vars["alice"], parts...)
		st.waitIdle()
		return id
	}
	binary := upload("finalizer binary", part{"file", "broken.mp4", "video/mp4", mp4(9<<20 + 16)}, part{name: "target_kind", body: "binary_asset"})
	csv := upload("finalizer csv", part{"file", "broken.csv", "text/csv", salesHeader + "2026-01-01,C,P,1,1,1,\n"}, part{name: "target_kind", body: "sales_record"})

	const chunks = "UPDATE file_import_chunks SET "
	const imports = "UPDATE file_imports SET "
	for _, s := range []struct {
		name, id string
		changes  []string
	}{
		{"already completed", binary, nil},
		{"asset missing", binary, []string{"DELETE FROM binary_assets WHERE file_import_id = ?"}},
		{"asset not completed", binary, []string{"UPDATE binary_assets SET status = 'failed' WHERE file_import_id = ?"}},
		{"chunk unfinished", binary, []string{imports + "status = 'processing' WHERE id = ?", chunks + "status = 'processing' WHERE file_import_id = ? AND chunk_index = 1"}},
		{"chunk failed", binary, []string{imports + "status = 'processing' WHERE id = ?", chunks + "status = 'failed' WHERE file_import_id = ? AND chunk_index = 1"}},
		{"all chunks failed", binary, []string{imports + "status = 'processing' WHERE id = ?", chunks + "status = 'failed' WHERE file_import_id = ?"}},
		{"byte gap", binary, []string{imports + "status = 'processing' WHERE id = ?", chunks + "start_byte = start_byte + 1 WHERE file_import_id = ? AND chunk_index = 1"}},
		{"first byte", binary, []string{imports + "status = 'processing' WHERE id = ?", chunks + "start_byte = 1 WHERE file_import_id = ? AND chunk_index = 0"}},
		{"end before start", binary, []string{imports + "status = 'processing' WHERE id = ?", chunks + "end_byte = start_byte - 1 WHERE file_import_id = ? AND chunk_index = 1"}},
		{"bytes missing", binary, []string{imports + "status = 'processing' WHERE id = ?", chunks + "end_byte = NULL WHERE file_import_id = ? AND chunk_index = 1"}},
		{"index gap", binary, []string{imports + "status = 'processing' WHERE id = ?", chunks + "chunk_index = 2 WHERE file_import_id = ? AND chunk_index = 1"}},
		{"chunk size", binary, []string{imports + "status = 'processing' WHERE id = ?", chunks + "byte_size = byte_size + 1, end_byte = end_byte + 1 WHERE file_import_id = ? AND chunk_index = 1"}},
		{"total size", binary, []string{imports + "status = 'processing', byte_size = byte_size + 1, total_bytes = total_bytes + 1 WHERE id = ?"}},
		{"source checksum differs", binary, []string{imports + "status = 'processing', source_checksum = REPEAT('0', 64) WHERE id = ?"}},
		{"source checksum missing", binary, []string{imports + "status = 'processing', source_checksum = NULL WHERE id = ?"}},
		{"both checksums missing", binary, []string{imports + "status = 'processing', source_checksum = NULL, reassembled_checksum = NULL WHERE id = ?"}},
		{"chunk object missing", binary, []string{imports + "status = 'processing' WHERE id = ?", chunks + "s3_key = 'imports/none' WHERE file_import_id = ? AND chunk_index = 1"}},
		{"content type missing", binary, []string{imports + "status = 'processing', content_type = NULL WHERE id = ?"}},
		{"no chunks", binary, []string{imports + "status = 'processing' WHERE id = ?", "DELETE FROM file_import_chunks WHERE file_import_id = ?"}},
		{"import missing", "999999", nil},
		{"rows failed", csv, []string{chunks + "status = 'failed', processed_rows = 0 WHERE file_import_id = ?"}},
		{"rows partially failed", csv, []string{chunks + "status = 'failed', processed_rows = 1 WHERE file_import_id = ?"}},
		{"rows with errors", csv, []string{chunks + "status = 'completed_with_errors', failed_rows = 1 WHERE file_import_id = ?"}},
	} {
		restore := st.snapshot(s.id)
		for _, change := range s.changes {
			must(st.db.Exec(change, s.id))
		}
		job := st.enqueueFinalizer(csv, s.id)
		st.waitIdle()
		fmt.Fprintf(c.out, "### finalizer %s\n%s\n", s.name, st.failure(job))
		dumpTable(c.out, st.db, "file_imports", "WHERE id = "+s.id, asIs)
		dumpTable(c.out, st.db, "binary_assets", "WHERE file_import_id = "+s.id, asIs)
		c.json("finalizer show "+s.name, "GET", path+"/"+s.id, c.vars["alice"], "")
		restore()
	}
}

// snapshot 取り込みの関連行を控え、元に戻す関数を返す。
func (s *state) snapshot(id string) func() {
	copies := [][2]string{{"file_imports", "id"}, {"file_import_chunks", "file_import_id"}, {"binary_assets", "file_import_id"}}
	for _, t := range copies {
		must(s.db.Exec("DROP TABLE IF EXISTS saved_" + t[0]))
		must(s.db.Exec("CREATE TABLE saved_"+t[0]+" AS SELECT * FROM "+t[0]+" WHERE "+t[1]+" = ?", id))
	}
	return func() {
		for i := len(copies) - 1; i > 0; i-- {
			must(s.db.Exec("DELETE FROM "+copies[i][0]+" WHERE "+copies[i][1]+" = ?", id))
		}
		for _, t := range copies {
			must(s.db.Exec("REPLACE INTO " + t[0] + " SELECT * FROM saved_" + t[0]))
			must(s.db.Exec("DROP TABLE saved_" + t[0]))
		}
	}
}

// enqueueFinalizer 既存の完了処理ジョブを手本に、別の取り込みの完了処理を積む。
func (s *state) enqueueFinalizer(template, id string) int64 {
	var arguments string
	if err := s.queue.QueryRow("SELECT arguments FROM solid_queue_jobs WHERE class_name = 'FileImportFinalizerJob' AND JSON_EXTRACT(arguments, '$.arguments[0]') = CAST(? AS SIGNED) ORDER BY id LIMIT 1", template).Scan(&arguments); err != nil {
		panic(err)
	}
	arguments = strings.Replace(arguments, `"arguments":[`+template+`]`, `"arguments":[`+id+`]`, 1)
	tx := must(s.queue.Begin())
	defer tx.Rollback()
	job := must(must(tx.Exec(`INSERT INTO solid_queue_jobs (queue_name, class_name, arguments, priority, active_job_id, scheduled_at, created_at, updated_at)
		VALUES ('file_import', 'FileImportFinalizerJob', ?, 0, UUID(), NOW(6), NOW(6), NOW(6))`, arguments)).LastInsertId())
	must(tx.Exec("INSERT INTO solid_queue_ready_executions (job_id, queue_name, priority, created_at) SELECT id, queue_name, priority, NOW(6) FROM solid_queue_jobs WHERE id = ?", job))
	if err := tx.Commit(); err != nil {
		panic(err)
	}
	return job
}

// failure ジョブが失敗していれば例外のクラスと文言を返す。
func (s *state) failure(job int64) string {
	var raw []byte
	if err := s.queue.QueryRow("SELECT error FROM solid_queue_failed_executions WHERE job_id = ?", job).Scan(&raw); err != nil {
		return "no failure"
	}
	var e struct {
		Class   string `json:"exception_class"`
		Message string `json:"message"`
	}
	must(0, json.Unmarshal(raw, &e))
	return e.Class + ": " + e.Message
}
