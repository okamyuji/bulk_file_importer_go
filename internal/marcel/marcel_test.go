package marcel

import (
	"bytes"
	"cmp"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/okamyuji/bulk_file_importer_go/internal/golden"
)

// 判定名がそのまま出る事例（バイナリの成功と、非対応形式のエラー文）で照合する。
func TestTypeForMatchesRuby(t *testing.T) {
	checked := 0
	for _, c := range golden.Load[struct {
		Body  []byte    `json:"body"`
		Name  string    `json:"name"`
		OK    [2]string `json:"ok"`
		Error string    `json:"error"`
	}](t, "classify") {
		slices.Reverse(c.Body)
		got, err := TypeFor(bytes.NewReader(c.Body), c.Name)
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case c.OK[1] != "":
			checked++
			if got != c.OK[1] {
				t.Errorf("TypeFor(%.20q, %q) = %s, want %s", c.Body, c.Name, got, c.OK[1])
			}
		case len(c.Error) > 22 && c.Error[:22] == "unsupported file type:":
			checked++
			if want := c.Error[24 : len(c.Error)-1]; got != want {
				t.Errorf("TypeFor(%.20q, %q) = %s, want %s", c.Body, c.Name, got, want)
			}
		}
	}
	if checked < 1000 {
		t.Fatalf("only %d cases named a type", checked)
	}
}

func TestTypeForReportsReadAndSeekFailures(t *testing.T) {
	want := errors.New("broken")
	for name, f := range map[string]*brokenFile{"read": {read: want}, "first seek": {seek: want}, "second seek": {seek: want, after: 1}} {
		if _, err := TypeFor(f, "a.png"); !errors.Is(err, want) {
			t.Errorf("%s: err = %v, want %v", name, err, want)
		}
	}
}

type brokenFile struct {
	read, seek error
	after      int
}

func (f *brokenFile) Read([]byte) (int, error) { return 0, cmp.Or(f.read, io.EOF) }

func (f *brokenFile) Seek(int64, int) (int64, error) {
	if f.after > 0 {
		f.after--
		return 0, nil
	}
	return 0, f.seek
}

// 範囲つきの規則は、範囲の最後の位置から始まる並びまでを一致とみなす。
func TestRuleMatchesUpToTheEndOfItsRange(t *testing.T) {
	r := rule{Offset: []int{2, 5}, Bytes: []byte("abc")}
	for at, want := range map[int]bool{1: false, 2: true, 5: true, 6: false} {
		head := append(bytes.Repeat([]byte("."), at), "abc......"...)
		if got := r.match(head); got != want {
			t.Errorf("match at %d = %v, want %v", at, got, want)
		}
	}
	if r.match([]byte("a")) {
		t.Error("a file shorter than the offset must not match")
	}
}

func TestWindowCoversEveryRule(t *testing.T) {
	for _, r := range []rule{{Offset: []int{10}, Bytes: []byte("abc")}, {Offset: []int{4, 10}, Bytes: []byte("abc")}} {
		db := &database{}
		db.prepare([]rule{r})
		if db.window != 13 {
			t.Errorf("window for %v = %d, want 13", r.Offset, db.window)
		}
	}
	db := &database{}
	db.prepare([]rule{{Offset: []int{10}, Regex: "a"}})
	if db.window != 10+regexWindow {
		t.Errorf("window for a pattern = %d, want %d", db.window, 10+regexWindow)
	}
}
