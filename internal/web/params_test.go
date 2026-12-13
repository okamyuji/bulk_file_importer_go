package web

import (
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/okamyuji/bulk_file_importer_go/internal/audit"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

const formType = "application/x-www-form-urlencoded"

func parse(t *testing.T, query, contentType, body string) (params, error) {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "/?"+query, strings.NewReader(body))
	r.Header.Set("Content-Type", contentType)
	p, uploads, err := parseParams(r)
	for _, u := range uploads {
		u.discard()
	}
	return p, err
}

func fields(t *testing.T, count, size int, file bool) (contentType, body string) {
	t.Helper()
	var b strings.Builder
	w := multipart.NewWriter(&b)
	value := []byte(strings.Repeat("x", size))
	for i := range count {
		create := w.CreateFormField
		if file {
			create = func(name string) (io.Writer, error) { return w.CreateFormFile(name, "a.txt") }
		}
		part, err := create(fmt.Sprintf("f%d", i))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(value); err != nil {
			t.Fatal(err)
		}
	}
	w.Close()
	return w.FormDataContentType(), b.String()
}

func TestParamsLimits(t *testing.T) {
	nested := func(depth int) string { return "a" + strings.Repeat("[b]", depth) + "=1" }
	array := func(depth int) string { return strings.Repeat("[", depth) + "1" + strings.Repeat("]", depth) }
	type input struct{ query, contentType, body string }
	multipartInput := func(count, size int, file bool) input {
		ct, body := fields(t, count, size, file)
		return input{"", ct, body}
	}
	for name, tc := range map[string]struct{ ok, bad input }{
		"query depth":     {input{query: nested(99)}, input{query: nested(100)}},
		"form depth":      {input{"", formType, nested(31)}, input{"", formType, nested(32)}},
		"form pairs":      {input{"", formType, strings.Repeat("a=1&", 4095) + "a=1"}, input{"", formType, strings.Repeat("a=1&", 4096) + "a=1"}},
		"json depth":      {input{"", "application/json", array(100)}, input{"", "application/json", array(101)}},
		"json objects":    {input{"", "application/json", strings.Repeat(`{"a":`, 100) + "1" + strings.Repeat("}", 100)}, input{"", "application/json", strings.Repeat(`{"a":`, 101) + "1" + strings.Repeat("}", 101)}},
		"json empty leaf": {input{"", "application/json", strings.Repeat("[", 101) + strings.Repeat("]", 101)}, input{"", "application/json", strings.Repeat("[", 102) + strings.Repeat("]", 102)}},
		"json bytes":      {input{"", "application/json", strings.Repeat(" ", 1<<20-1) + "1"}, input{"", "application/json", strings.Repeat(" ", 1<<20) + "1"}},
		"form bytes":      {input{"", formType, "a=" + strings.Repeat("x", 4<<20-2)}, input{"", formType, "a=" + strings.Repeat("x", 4<<20-1)}},
		"parts":           {multipartInput(4095, 1, false), multipartInput(4096, 1, false)},
		"files":           {multipartInput(127, 1, true), multipartInput(128, 1, true)},
		"total of fields": {multipartInput(4, 4<<20-43, false), multipartInput(4, 4<<20-42, false)},
		"one field":       {multipartInput(1, 16<<20-43, false), multipartInput(1, 16<<20-42, false)},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parse(t, tc.ok.query, tc.ok.contentType, tc.ok.body); err != nil {
				t.Errorf("at the limit: %v", err)
			}
			if _, err := parse(t, tc.bad.query, tc.bad.contentType, tc.bad.body); err != errBadParams {
				t.Errorf("over the limit: err = %v", err)
			}
		})
	}
}

func TestMultipartCountsHeaders(t *testing.T) {
	name := strings.Repeat("n", 9<<20)
	for label, disposition := range map[string]string{
		"field names": `name="` + name + `"`,
		"file names":  `name="f"; filename="` + name + `"`,
		"ignored":     `filler="` + name + `"`,
	} {
		part := "--x\r\nContent-Disposition: form-data; " + disposition + "\r\n\r\n1\r\n"
		for count, want := range map[int]error{1: nil, 2: errBadParams} {
			if _, err := parse(t, "", "multipart/form-data; boundary=x", strings.Repeat(part, count)+"--x--\r\n"); err != want {
				t.Errorf("%s x%d: err = %v, want %v", label, count, err, want)
			}
		}
	}
}

type zeros struct{}

func (zeros) Read(b []byte) (int, error) { return len(b), nil }

func TestMultipartStopsAtTheBodyLimit(t *testing.T) {
	body := io.MultiReader(strings.NewReader("--x\r\n\r\n"), io.LimitReader(zeros{}, 10<<30), strings.NewReader("\r\n--x--\r\n"))
	r := httptest.NewRequest(http.MethodPost, "/", body)
	r.Header.Set("Content-Type", "multipart/form-data; boundary=x")
	if _, _, err := parseParams(r); err != errBadParams {
		t.Errorf("err = %v", err)
	}
}

func TestOversizedRequestHeadsAreRejected(t *testing.T) {
	long := func(n int) string { return strings.Repeat("a", n) }
	for name, tc := range map[string]struct {
		uri, header, value string
		want               bool
	}{
		"query at the limit": {"/?" + long(10240), "X-A", "", false},
		"query":              {"/?" + long(10241), "X-A", "", true},
		"path at the limit":  {"/" + long(8191), "X-A", "", false},
		"path":               {"/" + long(8192), "X-A", "", true},
		"uri at the limit":   {"/" + long(4000) + "?" + long(8286), "X-A", "", false},
		"uri":                {"/" + long(4000) + "?" + long(8287), "X-A", "", true},
		"value at the limit": {"/", "X-A", long(81920), false},
		"value":              {"/", "X-A", long(81921), true},
		"name at the limit":  {"/", long(256), "", false},
		"name":               {"/", long(257), "", true},
	} {
		r := httptest.NewRequest(http.MethodGet, tc.uri, nil)
		r.Header = http.Header{tc.header: {tc.value}}
		if got := oversizedHead(r); got != tc.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Host = long(81920)
	if oversizedHead(r) {
		t.Error("a host at the limit is rejected")
	}
	r.Host = long(81921)
	if !oversizedHead(r) {
		t.Error("a long host is accepted")
	}
	head := func(size int) *http.Request {
		r := httptest.NewRequest(http.MethodGet, "/?q", nil)
		r.Host, r.Header = "x", http.Header{"A": {long(60000)}}
		rest := size - len("GET /?q HTTP/1.1\r\nHost: x\r\nA: \r\nB: \r\n\r\n") - 60000
		r.Header.Set("B", long(rest))
		return r
	}
	if oversizedHead(head(114688)) {
		t.Error("a head at the limit is rejected")
	}
	r = head(114689)
	if !oversizedHead(r) {
		t.Error("a head over the limit is accepted")
	}
	w := httptest.NewRecorder()
	(&Server{}).ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest || w.Body.Len() != 0 || w.Header().Get("Connection") != "close" {
		t.Errorf("response = %d %q %v", w.Code, w.Body, w.Header())
	}
}

func TestNestedNames(t *testing.T) {
	for query, want := range map[string]string{
		"u[a]=1&u[b][c]=2": "map[u:map[a:1 b:map[c:2]]]",
		"a[]=1&a[]=2":      "map[a:[1 2]]",
		"a[b=1":            "map[a[b:1]",
		"=1&&a":            "map[a:<nil>]",
		"a=1&a[b]=2":       "malformed parameters",
		"a=1&a[]=2":        "malformed parameters",
	} {
		p, err := parse(t, query, formType, "")
		got := fmt.Sprint(map[string]any(p))
		if err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%s: %s, want %s", query, got, want)
		}
	}
}

func TestMultipartDepthLimit(t *testing.T) {
	for depth, want := range map[int]error{31: nil, 32: errBadParams} {
		body := "--x\r\nContent-Disposition: form-data; name=\"a" + strings.Repeat("[b]", depth) + "\"\r\n\r\n1\r\n--x--\r\n"
		if _, err := parse(t, "", "multipart/form-data; boundary=x", body); err != want {
			t.Errorf("depth %d: err = %v", depth, err)
		}
	}
}

func TestBrokenQueryLeavesUsableParams(t *testing.T) {
	p, err := parse(t, "a=%zz", formType, "")
	if err != errBadParams || p == nil {
		t.Errorf("params = %v, err = %v", p, err)
	}
}

func TestErrorPageMapsStaleRowsToConflict(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/file_imports/1/retry", nil)
	r.Header.Set("Accept", "application/json")
	resp := (&Server{}).errorPage(&request{Request: r, path: r.URL.Path}, fmt.Errorf("retry: %w", store.ErrStale))
	if resp.status != http.StatusConflict {
		t.Errorf("status = %d", resp.status)
	}
}

func TestErrorLogKeepsThePathOnOneLine(t *testing.T) {
	var log strings.Builder
	r := httptest.NewRequest(http.MethodGet, "/a%0aAUDIT%20x", nil)
	(&Server{log: audit.New(&log, "info")}).errorPage(&request{Request: r, path: r.URL.Path}, io.ErrUnexpectedEOF)
	if got, want := log.String(), `GET "/a\nAUDIT x": unexpected EOF`+"\n"; got != want {
		t.Errorf("log = %q, want %q", got, want)
	}
}
