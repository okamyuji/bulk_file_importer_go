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
	"strings"
	"unicode/utf8"

	"github.com/okamyuji/bulk_file_importer_go/internal/railsfmt"
)

// maxFieldBytes ファイル以外の本文の上限。Rackのフォームの既定値と同じ。
const maxFieldBytes = 4 << 20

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

// parseParams クエリと本文を1つにまとめる。同じ名前は本文を優先する。
func parseParams(r *http.Request) (p params, uploads []*upload, err error) {
	p = params{}
	if err := parseForm(p, r.URL.RawQuery); err != nil {
		return nil, nil, err
	}
	body := params{}
	mediaType, options, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	switch mediaType {
	case "application/json", "text/x-json", "application/jsonrequest":
		err = parseJSON(body, r.Body)
	case "application/x-www-form-urlencoded":
		var raw []byte
		if raw, err = readField(r.Body); err == nil {
			err = parseForm(body, string(raw))
		}
	case "multipart/form-data":
		uploads, err = parseMultipart(body, r.Body, options["boundary"])
	}
	for k, v := range body {
		p[k] = v
	}
	if err == nil && !validText(map[string]any(p)) {
		err = errBadParams
	}
	return p, uploads, err
}

func readField(r io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxFieldBytes+1))
	if err != nil || len(raw) > maxFieldBytes {
		return nil, errBadParams
	}
	return raw, nil
}

func parseJSON(p params, r io.Reader) error {
	raw, err := readField(r)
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
	if m, ok := v.(map[string]any); ok {
		for k, v := range m {
			p[k] = v
		}
	} else {
		p["_json"] = v
	}
	return nil
}

func parseForm(p params, raw string) error {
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
		if err := assign(p, key, value); err != nil {
			return err
		}
	}
	return nil
}

// assign user[email]のような名前を入れ子にして代入する。
func assign(m map[string]any, key string, value any) error {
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
		return assign(child, inner+after, value)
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
	for {
		part, err := reader.NextRawPart()
		if errors.Is(err, io.EOF) {
			return uploads, nil
		}
		if err != nil {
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
			u, err := saveUpload(part, filename)
			if err != nil {
				return uploads, err
			}
			uploads = append(uploads, u)
			value = u
		} else {
			raw, err := readField(part)
			if err != nil {
				return uploads, err
			}
			value = string(raw)
		}
		if err := assign(p, m[1]+m[2], value); err != nil {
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
