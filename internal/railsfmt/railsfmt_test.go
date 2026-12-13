package railsfmt

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/okamyuji/bulk_file_importer_go/internal/golden"
)

func TestFilenamesMatchRuby(t *testing.T) {
	for _, c := range golden.Load[struct {
		Header      []byte  `json:"header"`
		Name        []byte  `json:"name"`
		Disposition *string `json:"disposition"`
	}](t, "filenames") {
		got, ok := UploadFilename(string(c.Header))
		if !ok || got != string(c.Name) {
			t.Errorf("UploadFilename(%q) = %q, %v, want %q", c.Header, got, ok, c.Name)
		}
		if c.Disposition != nil {
			if d := AttachmentDisposition(got); d != *c.Disposition {
				t.Errorf("AttachmentDisposition(%q) =\n%s want\n%s", got, d, *c.Disposition)
			}
		}
	}
}

func TestUploadFilenameVariants(t *testing.T) {
	for in, want := range map[string]string{
		`form-data; name="file"; filename=a.csv`:                                   "a.csv",
		`form-data; filename*=UTF-8''%E5%A3%B2.csv; name="file"; filename="x.csv"`: "売.csv",
		`form-data; name="file"; filename=""`:                                      "",
	} {
		if got, ok := UploadFilename(in); !ok || got != want {
			t.Errorf("UploadFilename(%q) = %q, %v, want %q", in, got, ok, want)
		}
	}
	if _, ok := UploadFilename(`form-data; name="filename"`); ok {
		t.Error("a field without filename must not be treated as an upload")
	}
}

func TestJSONMatchesRuby(t *testing.T) {
	type in struct {
		A string  `json:"a"`
		B *string `json:"b"`
		C []Float `json:"c"`
		D bool    `json:"d"`
	}
	for _, c := range golden.Load[struct {
		In    string `json:"in"`
		HTML  string `json:"html"`
		Plain string `json:"plain"`
	}](t, "json") {
		var v in
		if err := json.Unmarshal([]byte(c.In), &v); err != nil {
			t.Fatal(err)
		}
		want := c.Plain
		// 配列の先頭はRuby側では整数の1なので、浮動小数の書式だけを別に確かめる。
		v.C = v.C[1:]
		want = replaceOnce(want, "[1,1.5", "[1.5")
		if got := string(JSON(v)); got != want {
			t.Errorf("JSON =\n%s want\n%s", got, want)
		}
		if got := string(HTMLSafeJSON(v)); got != replaceOnce(c.HTML, "[1,1.5", "[1.5") {
			t.Errorf("HTMLSafeJSON =\n%s want\n%s", got, c.HTML)
		}
	}
}

func replaceOnce(s, old, repl string) string {
	for i := range s {
		if len(s)-i >= len(old) && s[i:i+len(old)] == old {
			return s[:i] + repl + s[i+len(old):]
		}
	}
	return s
}

func TestJSONKeepsEscapedBackslashBeforeU2028(t *testing.T) {
	if got := string(JSON(`\u2028`)); got != `"\\u2028"` {
		t.Errorf("JSON = %s", got)
	}
}

func TestTimeIsTruncatedToMilliseconds(t *testing.T) {
	v := Time{time.Date(2026, 1, 2, 3, 4, 5, 9_999_999, time.FixedZone("JST", 9*3600))}
	if got := string(JSON(v)); got != `"2026-01-01T18:04:05.009Z"` {
		t.Errorf("JSON = %s", got)
	}
}
