package rcsv

import (
	"encoding/json/v2"
	"slices"
	"testing"

	"github.com/okamyuji/bulk_file_importer_go/internal/golden"
)

// pairs Row#to_h と同じく、同名の列は最初の値を残す。
func pairs(tb Table) [][][2]*string {
	out := [][][2]*string{}
	for _, row := range tb.Rows {
		seen := map[string]bool{}
		fields := [][2]*string{}
		for i := range max(len(row), len(tb.Headers)) {
			var h, v *string
			if i < len(tb.Headers) {
				h = tb.Headers[i]
			}
			if i < len(row) {
				v = row[i]
			}
			key := "nil"
			if h != nil {
				key = "s" + *h
			}
			if !seen[key] {
				seen[key] = true
				fields = append(fields, [2]*string{h, v})
			}
		}
		out = append(out, fields)
	}
	return out
}

func TestParseLiberalMatchesRuby(t *testing.T) {
	for _, c := range golden.Load[struct {
		In    []byte         `json:"in"`
		OK    [][][2]*string `json:"ok"`
		Error string         `json:"error"`
	}](t, "csv") {
		tb, err := Parse(string(c.In), Liberal)
		if c.Error != "" {
			if err == nil || err.Error() != c.Error {
				t.Errorf("Parse(%q) err = %v, want %s", c.In, err, c.Error)
			}
			continue
		}
		if err != nil {
			t.Errorf("Parse(%q) unexpected error %v", c.In, err)
			continue
		}
		got, _ := json.Marshal(pairs(tb))
		want, _ := json.Marshal(c.OK)
		if string(got) != string(want) {
			t.Errorf("Parse(%q) = %s, want %s", c.In, got, want)
		}
	}
}

func TestRowGetReturnsFirstMatchingColumn(t *testing.T) {
	tb, err := Parse("a,a,b\n1,2\n", Liberal)
	if err != nil {
		t.Fatal(err)
	}
	if got := tb.Get(0, "a"); got == nil || *got != "1" {
		t.Errorf("a = %v, want 1", got)
	}
	if got := tb.Get(0, "b"); got != nil {
		t.Errorf("b = %q, want nil for a short row", *got)
	}
	if got := tb.Get(0, "zzz"); got != nil {
		t.Errorf("zzz = %q, want nil", *got)
	}
}

func TestParseStrictRejectsBareQuote(t *testing.T) {
	if _, err := Parse("a,b\"c\n", Strict); err == nil {
		t.Error("want an error for a quote inside an unquoted field")
	}
}

func TestParseLineMatchesRuby(t *testing.T) {
	for _, c := range golden.Load[struct {
		In    []byte    `json:"in"`
		OK    []*string `json:"ok"`
		Error string    `json:"error"`
	}](t, "csv_line") {
		line, err := ParseLine(string(c.In))
		if c.Error != "" {
			if err == nil || err.Error() != c.Error {
				t.Errorf("ParseLine(%q) err = %v, want %s", c.In, err, c.Error)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseLine(%q) unexpected error %v", c.In, err)
			continue
		}
		same := func(a, b *string) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
		if !slices.EqualFunc(line, c.OK, same) {
			got, _ := json.Marshal(line)
			want, _ := json.Marshal(c.OK)
			t.Errorf("ParseLine(%q) = %s, want %s", c.In, got, want)
		}
	}
}

func TestHasExtraIgnoresBlankColumns(t *testing.T) {
	for in, want := range map[string]bool{"a,b\n1,2\n": false, "a,b\n1\n": false, "a,b\n1,2,, \n": false, "a,b\n1,2,,x\n": true, "a,b\n1,m\r2,n\n": true} {
		table, err := Parse(in, Liberal)
		if err != nil {
			t.Fatal(err)
		}
		if got := table.HasExtra(0); got != want {
			t.Errorf("HasExtra(%q) = %v", in, got)
		}
	}
}

func TestHasUnclosedQuote(t *testing.T) {
	for in, want := range map[string]bool{"a,b\n1,\"m\n2,n\n3,\"o\"\n": true, "a,b\n1,\"m\nn\"\n": false, "a,b\n1,\"m\"n\n": false, "a,b\n1\n": false} {
		table, err := Parse(in, Liberal)
		if err != nil {
			t.Fatal(err)
		}
		if got := table.HasUnclosedQuote(0); got != want {
			t.Errorf("HasUnclosedQuote(%q) = %v", in, got)
		}
	}
}
