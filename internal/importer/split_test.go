package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
	"github.com/okamyuji/bulk_file_importer_go/internal/storage"
)

func recorder() (map[string]string, PutFunc) {
	saved := map[string]string{}
	return saved, func(_ context.Context, key string, body []byte, _ storage.Object) error {
		saved[key] = string(body)
		return nil
	}
}

func TestSplitCSV(t *testing.T) {
	for name, tc := range map[string]struct {
		in     string
		saved  map[string]string
		chunks []Chunk
	}{
		"repeats the header and skips blank lines": {"\ufeffh\n1\n\n \x00\n2\n3", map[string]string{"p/chunk_000000.csv": "h\n1\n2\n", "p/chunk_000001.csv": "h\n3"},
			[]Chunk{{Key: "p/chunk_000000.csv", Start: 1, End: 2}, {Key: "p/chunk_000001.csv", Start: 3, End: 3}}},
		"exactly one chunk": {"h\n1\n2\n", map[string]string{"p/chunk_000000.csv": "h\n1\n2\n"}, []Chunk{{Key: "p/chunk_000000.csv", Start: 1, End: 2}}},
		"header only":       {"h", map[string]string{}, nil},
		"header with CR":    {"h\r", map[string]string{}, nil},
		"CRLF":              {"h\r\n1\r\n", map[string]string{"p/chunk_000000.csv": "h\r\n1\r\n"}, []Chunk{{Key: "p/chunk_000000.csv", Start: 1, End: 1}}},
	} {
		t.Run(name, func(t *testing.T) {
			saved, put := recorder()
			s, err := splitCSV(t.Context(), strings.NewReader(tc.in), "p", 2, put)
			if err != nil {
				t.Fatal(err)
			}
			if !maps.Equal(saved, tc.saved) || !reflect.DeepEqual(s.Chunks, tc.chunks) {
				t.Errorf("saved %q, chunks %+v", saved, s.Chunks)
			}
			if n := len(tc.chunks); n > 0 && s.Total != tc.chunks[n-1].End || n == 0 && s.Total != 0 {
				t.Errorf("Total = %d", s.Total)
			}
		})
	}
}

func TestSplitCSVErrors(t *testing.T) {
	for in, want := range map[string]string{
		"":               "FileImport::InputError: CSV is empty or has no header",
		" \t\nx\n":       "FileImport::InputError: CSV is empty or has no header",
		"h\nabc\xff\n":   "FileImport::InputError: CSV is not valid UTF-8",
		"h\n \xffabc\n":  "FileImport::InputError: CSV is not valid UTF-8",
		"h\na\xe3\x81\n": "FileImport::InputError: CSV is not valid UTF-8",
		"h\xff\n1\n":     "FileImport::InputError: CSV is not valid UTF-8",
		"h1,h2\rv,v\r":   "FileImport::InputError: CSV lines must end with LF or CRLF",
	} {
		_, put := recorder()
		_, err := splitCSV(t.Context(), strings.NewReader(in), "p", 2, put)
		e, ok := errors.AsType[*rubycompat.Error](err)
		if !ok || e.Class+": "+e.Message != want {
			t.Errorf("splitCSV(%q) error = %v, want %s", in, err, want)
		}
	}
}

func TestHeaderWithoutLFIsNotReadWhole(t *testing.T) {
	for _, text := range []string{"", "a", "aa", "aaa", "aaaa", "aaaaa"} {
		in := strings.NewReader("h1,h2\r" + text + strings.Repeat("あ,1\r", 100_000))
		size := in.Len()
		_, put := recorder()
		if _, err := splitCSV(t.Context(), in, "p", 2, put); err == nil || err.Error() != "CSV lines must end with LF or CRLF" {
			t.Errorf("error = %v", err)
		}
		if read := size - in.Len(); read > 100_000 {
			t.Errorf("read %d bytes", read)
		}
	}
}

func TestLinesLongerThanTheLimitAreRejected(t *testing.T) {
	long := func(n int) string { return "h\n" + strings.Repeat("x", n) + "\ny\n" }
	_, put := recorder()
	if s, err := splitCSV(t.Context(), strings.NewReader(long(1<<20-1)), "p", 9, put); err != nil || s.Total != 2 {
		t.Errorf("at the limit: %+v, %v", s, err)
	}
	for _, n := range []int{1 << 20, 4 << 20} {
		in := strings.NewReader(long(n))
		size := in.Len()
		if _, err := splitCSV(t.Context(), in, "p", 9, put); err == nil || err.Error() != "CSV line is longer than 1 MB" {
			t.Errorf("%d bytes: error = %v", n, err)
		}
		if read := size - in.Len(); read > 2<<20 {
			t.Errorf("read %d bytes", read)
		}
	}
}

func TestChunksAreLimitedByBytes(t *testing.T) {
	_, put := recorder()
	line := strings.Repeat("x", 1<<20-1) + "\n"
	s, err := splitCSV(t.Context(), strings.NewReader("h\n"+strings.Repeat(line, 9)), "p", 2000, put)
	if err != nil || len(s.Chunks) != 2 || s.Chunks[0].End != 8 || s.Chunks[1].Start != 9 {
		t.Errorf("chunks = %+v, %v", s.Chunks, err)
	}
	s, err = splitCSV(t.Context(), strings.NewReader("h\n"+line[:len(line)-1-2]+"\n"+strings.Repeat(line, 8)), "p", 2000, put)
	if err != nil || s.Chunks[0].End != 8 {
		t.Errorf("exactly 8 MB with the header: %+v, %v", s.Chunks, err)
	}
	s, err = splitCSV(t.Context(), strings.NewReader("h\n"+line[:len(line)-1-3]+"\n"+strings.Repeat(line, 8)), "p", 2000, put)
	if err != nil || s.Chunks[0].End != 9 {
		t.Errorf("one byte less: %+v, %v", s.Chunks, err)
	}
}

func TestLongHeaderWithLFIsReadWhole(t *testing.T) {
	saved, put := recorder()
	header := strings.Repeat("h", 60_000) + "\n"
	if s, err := splitCSV(t.Context(), strings.NewReader(header+"1\n"), "p", 2, put); err != nil || s.Total != 1 || saved["p/chunk_000000.csv"] != header+"1\n" {
		t.Errorf("error = %v", err)
	}
}

func TestSplitBinary(t *testing.T) {
	saved, put := recorder()
	s, err := splitBinary(t.Context(), strings.NewReader("abcde"), "p", 2, put)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"p/chunk_000000.bin": "ab", "p/chunk_000001.bin": "cd", "p/chunk_000002.bin": "e"}; !maps.Equal(saved, want) {
		t.Errorf("saved %q", saved)
	}
	if last := s.Chunks[2]; s.Total != 5 || last.Start != 4 || last.End != 4 || last.Size != 1 {
		t.Errorf("split = %+v", s)
	}
	if s.Checksum != "36bbe50ed96841d10443bcb670d6554f0a34b761be67ec9c4a8ad2c0c44ca42c" {
		t.Errorf("Checksum = %s", s.Checksum)
	}
	if _, err := splitBinary(t.Context(), strings.NewReader(""), "p", 2, put); err == nil || err.Error() != "binary file is empty" {
		t.Errorf("empty file: %v", err)
	}
}

func TestSplitStopsOnReadAndSaveFailures(t *testing.T) {
	boom := errors.New("boom")
	_, put := recorder()
	failing := func(context.Context, string, []byte, storage.Object) error { return boom }
	for name, split := range map[string]func(context.Context, io.Reader, string, int, PutFunc) (Split, error){"csv": splitCSV, "binary": splitBinary} {
		for label, tc := range map[string]struct {
			r   io.Reader
			put PutFunc
		}{
			"read":          {iotest.ErrReader(boom), put},
			"read later":    {io.MultiReader(strings.NewReader("h\n1\n"), iotest.ErrReader(boom)), put},
			"save":          {strings.NewReader("h\n1\n2\n3\n"), failing},
			"save the last": {strings.NewReader("h\n1\n"), failing},
		} {
			if _, err := split(t.Context(), tc.r, "p", 2, tc.put); !errors.Is(err, boom) {
				t.Error(fmt.Sprintf("%s %s: error = %v", name, label, err))
			}
		}
	}
}

func TestQuotedFieldsStayInOneChunk(t *testing.T) {
	line := strings.Repeat("x", 1<<20-1) + "\n"
	for name, tc := range map[string]struct {
		in     string
		size   int
		ranges [][2]int64
	}{
		"blank lines in the field":  {"1,x\n2,\"p\n\nq\"\n3,z\n", 2, [][2]int64{{1, 2}, {3, 3}}},
		"closes and opens again":    {"\"p\nq\",\"r\ns\"\n3,z\n", 1, [][2]int64{{1, 1}, {2, 2}}},
		"quotes that open no field": {"1,5\"\n2,\"a\"\"b\"\n3,\"\"\n", 1, [][2]int64{{1, 1}, {2, 2}, {3, 3}}},
		"doubled quote at the end":  {"1,\"a\"\"\nb\"\n2,z\n", 1, [][2]int64{{1, 1}, {2, 2}}},
		"fields that are closed":    {"\"Tokyo,\"\n\"a\"\",\",b\nx\"y,\"z\"\n\"a\" b,\"c,\"\n,\"\",\"\"\n5\",6\"\n", 1, [][2]int64{{1, 1}, {2, 2}, {3, 3}, {4, 4}, {5, 5}, {6, 6}}},
		"quotes outside the field":  {"5\",\"p\nq\"\n\"p\nq\",5\"\n3,z\n", 1, [][2]int64{{1, 1}, {2, 2}, {3, 3}}},
		"255 more lines":            {"1,\"p\n" + strings.Repeat("q\n", 254) + "r\"\n2,z\n", 1, [][2]int64{{1, 1}, {2, 2}}},
		"256 more lines":            {"1,\"p\n" + strings.Repeat("q\n", 255) + "2,z\n", 1, [][2]int64{{1, 1}, {2, 2}}},
		"closed past 8 MB":          {"1,\"p\n" + strings.Repeat(line, 9) + "q\"\n2,z\n", 2000, [][2]int64{{1, 1}, {2, 2}}},
		"open at 16 MB":             {"1,\"p\n" + line[9:] + strings.Repeat(line, 16), 1, [][2]int64{{1, 1}, {2, 2}}},
		"open below 16 MB":          {"1,\"p\n" + line[10:] + strings.Repeat(line, 16), 1, [][2]int64{{1, 1}}},
	} {
		t.Run(name, func(t *testing.T) {
			saved, put := recorder()
			s, err := splitCSV(t.Context(), strings.NewReader("a,b\n"+tc.in), "p", tc.size, put)
			if err != nil {
				t.Fatal(err)
			}
			var ranges [][2]int64
			var joined strings.Builder
			for _, c := range s.Chunks {
				ranges = append(ranges, [2]int64{c.Start, c.End})
				joined.WriteString(strings.TrimPrefix(saved[c.Key], "a,b\n"))
			}
			if !reflect.DeepEqual(ranges, tc.ranges) || s.Total != tc.ranges[len(tc.ranges)-1][1] {
				t.Errorf("ranges = %v, total = %d", ranges, s.Total)
			}
			if joined.String() != tc.in {
				t.Error("the rows are not saved as they are")
			}
		})
	}
}
