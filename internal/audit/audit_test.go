package audit

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
)

func lines(level string, f func(*Logger)) string {
	var b bytes.Buffer
	f(New(&b, level))
	return regexp.MustCompile(`"at":"\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z"`).ReplaceAllString(b.String(), `"at":T`)
}

func TestEventOrdersContextBeforePayload(t *testing.T) {
	got := lines("info", func(l *Logger) {
		ctx, cur := With(t.Context(), "req-1", "[req-1] ")
		l.Event(ctx, "auth.sign_up", "provider", "password")
		cur.UserID, cur.FileImportID = 7, 42
		l.Event(ctx, "file_import.created", "file_name", "<b>.csv", "byte_size", int64(3), "reasons", []string{}, "target_id", nil)
		l.Event(t.Context(), "auth.sign_out")
	})
	want := `[req-1] AUDIT {"request_id":"req-1","event":"auth.sign_up","at":T,"provider":"password"}
[req-1] AUDIT {"request_id":"req-1","user_id":7,"file_import_id":42,"event":"file_import.created","at":T,"file_name":"\u003cb\u003e.csv","byte_size":3,"reasons":[],"target_id":null}
AUDIT {"event":"auth.sign_out","at":T}
`
	if got != want {
		t.Errorf("got\n%swant\n%s", got, want)
	}
}

func TestEventRedactsAndTruncates(t *testing.T) {
	got := lines("info", func(l *Logger) {
		l.Event(t.Context(), "x", "token", "t", "long", strings.Repeat("あ", 301), "fits", strings.Repeat("a", 300))
	})
	if !strings.Contains(got, `"token":"[REDACTED]"`) || !strings.Contains(got, `"`+strings.Repeat("あ", 300)+`…"`) || !strings.Contains(got, `"`+strings.Repeat("a", 300)+`"}`) {
		t.Errorf("got %s", got)
	}
}

func TestLevelFiltersOutput(t *testing.T) {
	got := lines("warn", func(l *Logger) {
		l.Event(t.Context(), "x")
		l.Info(t.Context(), "info")
		l.Warn(t.Context(), "a %d", 1)
		l.Error(t.Context(), "b")
	})
	if got != "a 1\nb\n" {
		t.Errorf("got %q", got)
	}
	if got := lines("error", func(l *Logger) { l.Warn(t.Context(), "w"); l.Error(t.Context(), "e") }); got != "e\n" {
		t.Errorf("got %q", got)
	}
}

func TestTruncate(t *testing.T) {
	if Truncate("あいう", 2) != "あい" || Truncate("ab", 2) != "ab" {
		t.Error("Truncate must count characters")
	}
}
