package web

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/okamyuji/bulk_file_importer_go/internal/audit"
	"github.com/okamyuji/bulk_file_importer_go/internal/importer"
	"github.com/okamyuji/bulk_file_importer_go/internal/jobs"
	"github.com/okamyuji/bulk_file_importer_go/internal/queue"
	"github.com/okamyuji/bulk_file_importer_go/internal/railsfmt"
	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
	"github.com/okamyuji/bulk_file_importer_go/internal/storage"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

const (
	recentLimit       = 100
	maxFileNameChars  = 255
	blobKeyChars      = 28
	idempotencyPrefix = 12
)

type importJSON struct {
	ID                   int64         `json:"id"`
	FileName             string        `json:"file_name"`
	InputKind            string        `json:"input_kind"`
	TargetKind           string        `json:"target_kind"`
	ContentType          *string       `json:"content_type"`
	ByteSize             int64         `json:"byte_size"`
	Status               string        `json:"status"`
	TotalRows            int64         `json:"total_rows"`
	ProcessedRows        int64         `json:"processed_rows"`
	FailedRows           int64         `json:"failed_rows"`
	TotalBytes           int64         `json:"total_bytes"`
	ProcessedBytes       int64         `json:"processed_bytes"`
	FailedBytes          int64         `json:"failed_bytes"`
	TotalChunks          int64         `json:"total_chunks"`
	IdempotencyKey       string        `json:"idempotency_key"`
	SourceChecksum       *string       `json:"source_checksum"`
	ReassembledS3Key     *string       `json:"reassembled_s3_key"`
	ReassembledChecksum  *string       `json:"reassembled_checksum"`
	ErrorMessage         *string       `json:"error_message"`
	CreatedAt            railsfmt.Time `json:"created_at"`
	UpdatedAt            railsfmt.Time `json:"updated_at"`
	Progress             any           `json:"progress"`
	ReassembledDisplayAs *string       `json:"reassembled_display_name"`
}

// progress 進み具合の百分率。分母がなければ整数の0、あれば小数で返す。
func progress(f *store.FileImport) any {
	done, total := f.ProcessedRows+f.FailedRows, f.TotalRows
	if f.Binary() {
		done, total = f.ProcessedBytes+f.FailedBytes, f.TotalBytes
	}
	if total == 0 {
		return 0
	}
	return railsfmt.Float(math.Round(float64(done)/float64(total)*100*10) / 10)
}

func presentImport(f *store.FileImport) importJSON {
	v := importJSON{f.ID, f.FileName, f.InputKind, f.TargetKind, f.ContentType, f.ByteSize, f.Status, f.TotalRows, f.ProcessedRows, f.FailedRows,
		f.TotalBytes, f.ProcessedBytes, f.FailedBytes, f.TotalChunks, f.IdempotencyKey, f.SourceChecksum, f.ReassembledS3Key, f.ReassembledChecksum,
		f.ErrorMessage, railsfmt.Time{Time: f.CreatedAt}, railsfmt.Time{Time: f.UpdatedAt}, progress(f), nil}
	if f.ReassembledS3Key != nil && !rubycompat.Blank(*f.ReassembledS3Key) {
		v.ReassembledDisplayAs = &f.FileName
	}
	return v
}

type chunkJSON struct {
	ID            int64           `json:"id"`
	FileImportID  int64           `json:"file_import_id"`
	ChunkIndex    int64           `json:"chunk_index"`
	StartRow      *int64          `json:"start_row"`
	EndRow        *int64          `json:"end_row"`
	StartByte     *int64          `json:"start_byte"`
	EndByte       *int64          `json:"end_byte"`
	ByteSize      int64           `json:"byte_size"`
	Checksum      *string         `json:"checksum"`
	Status        string          `json:"status"`
	ProcessedRows int64           `json:"processed_rows"`
	FailedRows    int64           `json:"failed_rows"`
	RetryCount    int64           `json:"retry_count"`
	ErrorDetails  json.RawMessage `json:"error_details"`
	CreatedAt     railsfmt.Time   `json:"created_at"`
	UpdatedAt     railsfmt.Time   `json:"updated_at"`
}

func presentChunk(c *store.Chunk) chunkJSON {
	return chunkJSON{c.ID, c.FileImportID, c.ChunkIndex, c.StartRow, c.EndRow, c.StartByte, c.EndByte, c.ByteSize, c.Checksum, c.Status, c.ProcessedRows,
		c.FailedRows, c.RetryCount, c.ErrorDetails, railsfmt.Time{Time: c.CreatedAt}, railsfmt.Time{Time: c.UpdatedAt}}
}

type dataJSON struct {
	Data any `json:"data"`
}

func (s *Server) listImports(q *request) (*response, error) {
	list, err := s.db.RecentImports(q.Context(), q.user.ID, recentLimit)
	if err != nil {
		return nil, err
	}
	data := []importJSON{}
	for _, f := range list {
		data = append(data, presentImport(f))
	}
	return jsonResponse(http.StatusOK, dataJSON{data}), nil
}

// ownImport 自分の取り込みを読む。見せられなければ、その応答を返す。
func (s *Server) ownImport(q *request, query string) (*store.FileImport, *response, error) {
	f, err := s.db.Import(q.Context(), recordID(q.params.text("id")))
	if errors.Is(err, store.ErrNotFound) {
		return nil, jsonResponse(http.StatusNotFound, map[string]string{"error": "not_found"}), nil
	}
	if err != nil {
		return nil, nil, err
	}
	if f.UserID != q.user.ID {
		s.log.Event(q.Context(), "authz.forbidden", "policy", "FileImportPolicy", "query", query, "target_type", "FileImport", "target_id", f.ID)
		return nil, jsonResponse(http.StatusForbidden, map[string]string{"error": "forbidden"}), nil
	}
	return f, nil, nil
}

func (s *Server) showImport(q *request) (*response, error) {
	f, denied, err := s.ownImport(q, "show?")
	if f == nil {
		return denied, err
	}
	chunks, err := s.db.Chunks(q.Context(), f.ID)
	if err != nil {
		return nil, err
	}
	list := []chunkJSON{}
	for _, c := range chunks {
		list = append(list, presentChunk(c))
	}
	return jsonResponse(http.StatusOK, struct {
		Data   importJSON  `json:"data"`
		Chunks []chunkJSON `json:"chunks"`
	}{presentImport(f), list}), nil
}

func (s *Server) retryImport(q *request) (*response, error) {
	f, denied, err := s.ownImport(q, "retry?")
	if f == nil {
		return denied, err
	}
	audit.From(q.Context()).FileImportID = f.ID
	retried, err := s.jobs.Retry(q.Context(), f)
	if err != nil {
		return nil, err
	}
	s.log.Event(q.Context(), "file_import.retried", "retried_chunks", retried)
	return jsonResponse(http.StatusAccepted, map[string]int{"retried": retried}), nil
}

func (s *Server) createImport(q *request) (*response, error) {
	ctx := q.Context()
	file, ok := q.params["file"].(*upload)
	target := q.params.text("target_kind")
	if !ok || rubycompat.Blank(target) {
		return nil, statusError(http.StatusBadRequest)
	}
	kind, err := importer.Classify(file.file, file.filename, target, q.params.text("input_kind"))
	if e, ok := errors.AsType[*importer.UnsupportedFileError](err); ok {
		return jsonResponse(http.StatusUnprocessableEntity, map[string]string{"error": e.Error()}), nil
	}
	if err != nil {
		return nil, err
	}
	if rubycompat.Blank(file.filename) {
		return invalidResponse([]string{"File name can't be blank"}), nil
	}
	if utf8.RuneCountInString(file.filename) > maxFileNameChars {
		return invalidResponse([]string{fmt.Sprintf("File name is too long (maximum is %d characters)", maxFileNameChars)}), nil
	}

	key := sha256.Sum256(fmt.Appendf(nil, "%d|%s|%d|%d", q.user.ID, file.filename, file.size, time.Now().UnixMicro()))
	f := &store.FileImport{UserID: q.user.ID, FileName: file.filename, InputKind: kind.InputKind, TargetKind: target, ContentType: &kind.ContentType,
		ByteSize: file.size, Status: store.Pending, IdempotencyKey: hex.EncodeToString(key[:])}
	if f.Binary() {
		f.TotalBytes = file.size
	}
	if err := s.db.CreateImport(ctx, f); err != nil {
		return nil, err
	}
	if err := s.attach(q, f, file, kind.ContentType); err != nil {
		return nil, err
	}
	if err := s.db.UpdateImport(ctx, s.db.App, f, store.Set{"s3_prefix", f.Prefix()}); err != nil {
		return nil, err
	}

	audit.From(ctx).FileImportID = f.ID
	s.log.Event(ctx, "file_import.created", "file_name", file.filename, "byte_size", file.size, "content_type", kind.ContentType,
		"input_kind", kind.InputKind, "target_kind", target, "idempotency_prefix", f.IdempotencyKey[:idempotencyPrefix])
	if err := queue.Enqueue(ctx, s.db.Queue, jobs.Import(f.ID)); err != nil {
		return nil, err
	}
	return jsonResponse(http.StatusAccepted, dataJSON{presentImport(f)}), nil
}

// attach 元ファイルをS3に保存し、取り込みに結び付ける。
func (s *Server) attach(q *request, f *store.FileImport, file *upload, contentType string) error {
	video := strings.HasPrefix(contentType, "video/")
	blob := &store.Blob{Key: blobKey(), Filename: file.filename, ContentType: contentType, ServiceName: s.config.StorageService, ByteSize: file.size, Checksum: file.md5,
		Metadata: `{"identified":true,"analyzed":true}`}
	if video {
		blob.Metadata = `{"identified":true}`
	}
	if err := s.db.AttachSource(q.Context(), f.ID, blob); err != nil {
		return err
	}
	if _, err := file.file.Seek(0, io.SeekStart); err != nil {
		return err
	}
	object := storage.Object{ContentType: contentType, MD5: file.md5}
	if !strings.HasPrefix(contentType, "image/") {
		object.Disposition = railsfmt.AttachmentDisposition(file.filename)
	}
	if err := s.jobs.S3.Put(q.Context(), blob.Key, file.file, object); err != nil {
		return err
	}
	if video {
		return queue.Enqueue(q.Context(), s.db.Queue, jobs.Analyze(blob.ID))
	}
	return nil
}

func blobKey() string {
	const digits = "0123456789abcdefghijklmnopqrstuvwxyz"
	key := make([]byte, blobKeyChars)
	for i := range key {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(digits))))
		if err != nil {
			panic(err)
		}
		key[i] = digits[n.Int64()]
	}
	return string(key)
}
