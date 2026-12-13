package importer

import (
	"bufio"
	"errors"
	"io"
	"slices"
	"strings"

	"github.com/okamyuji/bulk_file_importer_go/internal/marcel"
	"github.com/okamyuji/bulk_file_importer_go/internal/rcsv"
	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
)

const (
	KindCSV    = "csv"
	KindBinary = "binary"
)

var (
	csvTypes    = []string{"text/csv", "application/csv", "application/vnd.ms-excel"}
	binaryTypes = []string{"image/jpeg", "image/png", "image/webp", "video/mp4", "video/quicktime"}
)

// UnsupportedFileError 受け付けないファイル。文言をそのまま利用者に返す。
type UnsupportedFileError struct{ message string }

func (e *UnsupportedFileError) Error() string { return e.message }

// Classification アップロードされたファイルの種別。
type Classification struct{ InputKind, ContentType string }

// Classify 内容と名前から種別を決め、取り込み先と合うかを確かめる。
func Classify(r io.ReadSeeker, name, target, requested string) (Classification, error) {
	contentType, err := marcel.TypeFor(r, name)
	if err != nil {
		return Classification{}, err
	}
	c := Classification{ContentType: contentType}
	switch {
	case slices.Contains(csvTypes, contentType) || strings.EqualFold(rubycompat.Extname(name), ".csv"):
		c.InputKind = KindCSV
		ok, err := validHeader(r, target)
		if err != nil {
			return Classification{}, err
		}
		if !ok {
			expected := "a supported CSV target"
			if h := ExpectedHeaders(target); h != nil {
				expected = strings.Join(h, ",")
			}
			return Classification{}, &UnsupportedFileError{"csv headers do not match " + rubycompat.Inspect(target) + "; expected " + expected}
		}
	case slices.Contains(binaryTypes, contentType):
		c.InputKind = KindBinary
	default:
		return Classification{}, &UnsupportedFileError{"unsupported file type: " + rubycompat.Inspect(contentType)}
	}
	if !rubycompat.Blank(requested) && requested != c.InputKind {
		return Classification{}, &UnsupportedFileError{"file is " + c.InputKind + ", not " + requested}
	}
	if c.InputKind == KindBinary && target != BinaryAsset {
		return Classification{}, &UnsupportedFileError{"invalid target_kind for binary: " + rubycompat.Inspect(target)}
	}
	return c, nil
}

func validHeader(r io.ReadSeeker, target string) (bool, error) {
	expected := ExpectedHeaders(target)
	if expected == nil {
		return false, nil
	}
	line, err := bufio.NewReader(io.LimitReader(r, maxHeaderBytes)).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return false, err
	}
	fields, err := rcsv.ParseLine(strings.TrimPrefix(line, "\xef\xbb\xbf"))
	if err != nil {
		return false, nil
	}
	return slices.EqualFunc(fields, expected, func(f *string, want string) bool { return f != nil && *f == want }), nil
}
