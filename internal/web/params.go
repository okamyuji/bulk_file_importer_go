package web

import (
	"bytes"
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/okamyuji/bulk_file_importer_go/internal/railsfmt"
)

// 認証の前に解析するため、1つの要求が使う資源を抑える。値はPuma、Rack、Railsに合わせた。
// maxJSONBytesだけは元のアプリになく、JSONを受け取る利用者の登録とログインに足りる大きさとした。
const (
	maxURIBytes         = 12 << 10
	maxPathBytes        = 8 << 10
	maxQueryBytes       = 10 << 10
	maxHeaderNameBytes  = 256
	maxHeaderValueBytes = 80 << 10
	maxHeadersBytes     = 112 << 10

	maxJSONBytes   = 1 << 20
	maxFormBytes   = 4 << 20
	maxQueryDepth  = 100
	maxFormDepth   = 32
	maxJSONDepth   = 100
	maxFormPairs   = 4096
	maxParts       = 4095
	maxFiles       = 127
	maxFieldsBytes = 16 << 20
	maxMultipart   = 10 << 30
)

var errBadParams = errors.New("malformed parameters")

// upload 一時ファイルに写したアップロード。
type upload struct {
	file     *os.File
	filename string
	size     int64
	md5      string
}

func (u *upload) discard() {
	u.file.Close()
	os.Remove(u.file.Name())
}

type params map[string]any

func (p params) text(key string) string {
	s, _ := p[key].(string)
	return s
}

// headerBytes 改行を含めたヘッダーの大きさ。
func headerBytes(h map[string][]string) int {
	total := 0
	for name, values := range h {
		for _, v := range values {
			total += len(name) + len(": ") + len(v) + len("\r\n")
		}
	}
	return total
}

// oversizedHead URLかヘッダーが長すぎるかどうか。
func oversizedHead(r *http.Request) bool {
	path, query, _ := strings.Cut(r.RequestURI, "?")
	if len(r.RequestURI) > maxURIBytes || len(path) > maxPathBytes || len(query) > maxQueryBytes || len(r.Host) > maxHeaderValueBytes {
		return true
	}
	for name, values := range r.Header {
		if len(name) > maxHeaderNameBytes || slices.ContainsFunc(values, func(v string) bool { return len(v) > maxHeaderValueBytes }) {
			return true
		}
	}
	// Goはr.HeaderからHostを除くが、Pumaは要求の行から末尾の空行までを数える。
	total := len(r.Method+" "+r.RequestURI+" HTTP/1.1\r\nHost: "+r.Host+"\r\n\r\n") + headerBytes(r.Header)
	return total > maxHeadersBytes
}

// parseParams クエリと本文を1つにまとめる。同じ名前は本文を優先する。
func parseParams(r *http.Request) (p params, uploads []*upload, err error) {
	p = params{}
	if err := parseForm(p, r.URL.RawQuery, maxQueryDepth); err != nil {
		return params{}, nil, err
	}
	body := params{}
	mediaType, options, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	switch mediaType {
	case "application/json", "text/x-json", "application/jsonrequest":
		err = parseJSON(body, r.Body)
	case "application/x-www-form-urlencoded":
		err = parseFormBody(body, r.Body)
	case "multipart/form-data":
		uploads, err = parseMultipart(body, http.MaxBytesReader(nil, r.Body, maxMultipart), options["boundary"])
	}
	for k, v := range body {
		p[k] = v
	}
	if err == nil && !validText(map[string]any(p)) {
		err = errBadParams
	}
	return p, uploads, err
}

func readField(r io.Reader, limit int) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil || len(raw) > limit {
		return nil, errBadParams
	}
	return raw, nil
}

func parseJSON(p params, r io.Reader) error {
	raw, err := readField(r, maxJSONBytes)
	if err != nil {
		return err
	}
	if len(raw) == 0 {
		return nil
	}
	if !utf8.Valid(raw) {
		return errBadParams
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return errBadParams
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return errBadParams
	}
	if jsonDepth(v) > maxJSONDepth {
		return errBadParams
	}
	if m, ok := v.(map[string]any); ok {
		for k, v := range m {
			p[k] = v
		}
	} else {
		p["_json"] = v
	}
	return nil
}

// jsonDepth 入れ子の深さ。Rubyのjsonと同じく、空の配列とオブジェクトは数えない。
func jsonDepth(v any) int {
	deepest := 0
	switch v := v.(type) {
	case []any:
		if len(v) == 0 {
			return 0
		}
		for _, e := range v {
			deepest = max(deepest, jsonDepth(e))
		}
	case map[string]any:
		if len(v) == 0 {
			return 0
		}
		for _, e := range v {
			deepest = max(deepest, jsonDepth(e))
		}
	default:
		return 0
	}
	return deepest + 1
}

func parseFormBody(p params, r io.Reader) error {
	raw, err := readField(r, maxFormBytes)
	if err != nil {
		return err
	}
	if bytes.Count(raw, []byte("&")) >= maxFormPairs {
		return errBadParams
	}
	return parseForm(p, string(raw), maxFormDepth)
}

func parseForm(p params, raw string, depth int) error {
	for pair := range strings.SplitSeq(raw, "&") {
		if pair == "" {
			continue
		}
		k, v, hasValue := strings.Cut(pair, "=")
		key, err := url.QueryUnescape(k)
		if err != nil {
			return errBadParams
		}
		var value any
		if hasValue {
			if value, err = url.QueryUnescape(v); err != nil {
				return errBadParams
			}
		}
		if err := assign(p, key, value, depth); err != nil {
			return err
		}
	}
	return nil
}

// assign user[email]のような名前を入れ子にして代入する。depthは残りの深さ。
func assign(m map[string]any, key string, value any, depth int) error {
	if depth == 0 {
		return errBadParams
	}
	name, rest := key, ""
	if i := strings.Index(key, "["); i > 0 {
		name, rest = key[:i], key[i:]
	}
	switch {
	case name == "":
		return nil
	case rest == "":
		m[name] = value
	case strings.HasPrefix(rest, "[]"):
		list, ok := m[name].([]any)
		if !ok && m[name] != nil {
			return errBadParams
		}
		m[name] = append(list, value)
	default:
		inner, after, ok := strings.Cut(rest[1:], "]")
		if !ok {
			m[key] = value
			return nil
		}
		child, isMap := m[name].(map[string]any)
		if !isMap {
			if m[name] != nil {
				return errBadParams
			}
			child = map[string]any{}
			m[name] = child
		}
		return assign(child, inner+after, value, depth-1)
	}
	return nil
}

func validText(v any) bool {
	switch v := v.(type) {
	case string:
		return utf8.ValidString(v)
	case *upload:
		return utf8.ValidString(v.filename)
	case []any:
		for _, e := range v {
			if !validText(e) {
				return false
			}
		}
	case map[string]any:
		for k, e := range v {
			if !utf8.ValidString(k) || !validText(e) {
				return false
			}
		}
	}
	return true
}

var partName = regexp.MustCompile(`(?i);\s*name=(?:"([^"]*)"|([^;\s]*))`)

func parseMultipart(p params, body io.Reader, boundary string) (uploads []*upload, err error) {
	if boundary == "" {
		return nil, errBadParams
	}
	reader := multipart.NewReader(body, boundary)
	fieldBytes := maxFieldsBytes
	for parts := 1; ; parts++ {
		part, err := reader.NextRawPart()
		if errors.Is(err, io.EOF) {
			return uploads, nil
		}
		if err != nil {
			return uploads, errBadParams
		}
		// 名前とファイル名はメモリに残るため、フォームの値と合わせて数える。
		if fieldBytes -= headerBytes(part.Header); parts > maxParts || fieldBytes < 0 {
			return uploads, errBadParams
		}
		disposition := part.Header.Get("Content-Disposition")
		m := partName.FindStringSubmatch(disposition)
		if m == nil {
			continue
		}
		filename, isFile := railsfmt.UploadFilename(disposition)
		var value any
		if isFile {
			// ファイルを選ばずに送信されたフォームの欄。
			if filename == "" {
				continue
			}
			if len(uploads) == maxFiles {
				return uploads, errBadParams
			}
			u, err := saveUpload(part, filename)
			if err != nil {
				return uploads, err
			}
			uploads = append(uploads, u)
			value = u
		} else {
			raw, err := readField(part, fieldBytes)
			if err != nil {
				return uploads, err
			}
			fieldBytes -= len(raw)
			value = string(raw)
		}
		if err := assign(p, m[1]+m[2], value, maxFormDepth); err != nil {
			return uploads, err
		}
	}
}

func saveUpload(r io.Reader, filename string) (*upload, error) {
	file, err := os.CreateTemp("", "bulk-file-importer-upload-")
	if err != nil {
		return nil, err
	}
	u := &upload{file: file, filename: filename}
	digest := md5.New()
	if u.size, err = io.Copy(io.MultiWriter(file, digest), r); err != nil {
		u.discard()
		if _, ok := errors.AsType[*os.PathError](err); ok {
			return nil, err
		}
		return nil, errBadParams
	}
	u.md5 = base64.StdEncoding.EncodeToString(digest.Sum(nil))
	return u, nil
}
