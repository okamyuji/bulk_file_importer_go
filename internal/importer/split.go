package importer

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
	"github.com/okamyuji/bulk_file_importer_go/internal/storage"
)

const (
	csvChunkRows     = 2000
	binaryChunkBytes = 8 << 20
)

// PutFunc 分割した1つ分を保存する。
type PutFunc func(ctx context.Context, key string, body []byte, o storage.Object) error

// Chunk 分割した1つ分の範囲。CSVは行、バイナリはバイトで表す。
type Chunk struct {
	Key        string
	Start, End int64
	Size       int64
}

// Split 分割の結果。CSVではTotalが行数、バイナリではバイト数になる。
type Split struct {
	Total    int64
	Chunks   []Chunk
	Checksum string
}

// SplitCSV 見出し行を付けたCSVに分けて保存する。空行は数えない。
func SplitCSV(ctx context.Context, r io.Reader, prefix string, put PutFunc) (Split, error) {
	return splitCSV(ctx, r, prefix, csvChunkRows, put)
}

func splitCSV(ctx context.Context, r io.Reader, prefix string, size int, put PutFunc) (Split, error) {
	lines, header, err := openCSV(r)
	if err != nil {
		return Split{}, err
	}

	var s Split
	var body strings.Builder
	rows, breaks := 0, 0
	flush := func() error {
		key := fmt.Sprintf("%s/chunk_%06d.csv", prefix, len(s.Chunks))
		if err := put(ctx, key, []byte(body.String()), storage.Object{}); err != nil {
			return err
		}
		s.Chunks = append(s.Chunks, Chunk{Key: key, Start: s.Total - int64(rows) + 1, End: s.Total})
		body.Reset()
		rows, breaks = 0, 0
		return nil
	}
	for {
		line, err := nextRow(lines, breaks > 0)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return Split{}, err
		}
		if rows == 0 {
			body.WriteString(header)
		}
		body.WriteString(line)
		if breaks == 0 {
			rows++
			s.Total++
		}
		breaks = fieldBreaks(line, breaks)
		if breaks == 0 && (rows == size || body.Len() >= maxChunkBytes) || body.Len() >= maxOpenChunkBytes {
			if err := flush(); err != nil {
				return Split{}, err
			}
		}
	}
	if rows > 0 {
		if err := flush(); err != nil {
			return Split{}, err
		}
	}
	return s, nil
}

// maxFieldBreaks 列は255字までなので、これより続く引用符は閉じ忘れとみなす。
const maxFieldBreaks = 255

// fieldBreaks 開いたままの列が、この行末までに何回改行したか。閉じていれば0。
func fieldBreaks(line string, breaks int) int {
	if breaks > 0 {
		line = `"` + line
	}
	if !endsInField(line) || breaks >= maxFieldBreaks {
		return 0
	}
	return breaks + 1
}

// endsInField 引用符つきの列が行末で閉じていないかどうか。
func endsInField(line string) bool {
	for more := true; more; _, line, more = strings.Cut(line, ",") {
		for strings.HasPrefix(line, `"`) {
			_, rest, closed := strings.Cut(line[1:], `"`)
			if !closed {
				return true
			}
			line = rest
		}
	}
	return false
}

// nextRow 次の行を返す。引用符で囲んだ列の途中でなければ空行を飛ばす。
func nextRow(r *bufio.Reader, inField bool) (string, error) {
	for {
		line, err := readLine(r)
		if err != nil {
			return "", err
		}
		if blank, err := blankLine(line); err != nil || !blank || inField {
			return line, err
		}
	}
}

// InputError アップロードされたファイルの誤りのクラス名。文面は利用者にそのまま返る。
const InputError = "FileImport::InputError"

// LFのないファイルを1行として丸ごとメモリに読まないための上限。
const (
	maxHeaderBytes = 64 << 10
	maxLineBytes   = 1 << 20
)

// maxChunkBytes ジョブは分割を丸ごとメモリに読むため、長い行が続くときは行数に達する前に区切る。
const maxChunkBytes = 8 << 20

// maxOpenChunkBytes 列の途中で区切ると分割全体が解析できなくなるため、列が閉じるまで待つ上限。
const maxOpenChunkBytes = 16 << 20

// openCSV BOMを読み飛ばし、見出し行を返す。
func openCSV(r io.Reader) (*bufio.Reader, string, error) {
	lines := bufio.NewReaderSize(r, maxHeaderBytes)
	if bom, _ := lines.Peek(3); string(bom) == "\ufeff" {
		lines.Discard(3)
	}
	line, err := lines.ReadSlice('\n')
	if errors.Is(err, bufio.ErrBufferFull) {
		line, err = wholeRunes(line), nil
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, "", err
	}
	header := string(line)
	if blank, err := blankLine(header); err != nil {
		return nil, "", err
	} else if blank {
		return nil, "", rubycompat.Errorf(InputError, "CSV is empty or has no header")
	}
	// CRは行の区切りとして扱わないため、ファイル全体が見出しになり0行で完了してしまう。
	if strings.Contains(strings.TrimSuffix(strings.TrimSuffix(header, "\n"), "\r"), "\r") {
		return nil, "", rubycompat.Errorf(InputError, "CSV lines must end with LF or CRLF")
	}
	return lines, header, nil
}

// wholeRunes 長さで切った末尾の、途中までの文字を除く。
func wholeRunes(b []byte) []byte {
	for n := len(b); n > len(b)-utf8.UTFMax && n > 0; n-- {
		if utf8.Valid(b[:n]) {
			return b[:n]
		}
	}
	return b
}

// readLine 改行を含む1行を返す。読むものがなければio.EOFを返す。
func readLine(r *bufio.Reader) (string, error) {
	var line []byte
	for {
		part, err := r.ReadSlice('\n')
		if line = append(line, part...); len(line) > maxLineBytes {
			return "", rubycompat.Errorf(InputError, "CSV line is longer than 1 MB")
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if len(line) > 0 && errors.Is(err, io.EOF) {
			err = nil
		}
		return string(line), err
	}
}

// blankLine String#stripが空になるかどうか。
func blankLine(line string) (bool, error) {
	if !utf8.ValidString(line) {
		return false, rubycompat.Errorf(InputError, "CSV is not valid UTF-8")
	}
	return rubycompat.Strip(line) == "", nil
}

// SplitBinary 決まった大きさに分けて保存し、全体のSHA-256を求める。
func SplitBinary(ctx context.Context, r io.Reader, prefix string, put PutFunc) (Split, error) {
	return splitBinary(ctx, r, prefix, binaryChunkBytes, put)
}

func splitBinary(ctx context.Context, r io.Reader, prefix string, size int, put PutFunc) (Split, error) {
	var s Split
	digest := sha256.New()
	buf := make([]byte, size)
	for {
		n, err := io.ReadFull(r, buf)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
			return Split{}, err
		}
		digest.Write(buf[:n])
		key := fmt.Sprintf("%s/chunk_%06d.bin", prefix, len(s.Chunks))
		if err := put(ctx, key, buf[:n], storage.Object{ContentType: "application/octet-stream"}); err != nil {
			return Split{}, err
		}
		s.Chunks = append(s.Chunks, Chunk{Key: key, Start: s.Total, End: s.Total + int64(n) - 1, Size: int64(n)})
		s.Total += int64(n)
	}
	if s.Total == 0 {
		return Split{}, rubycompat.Errorf(InputError, "binary file is empty")
	}
	s.Checksum = hex.EncodeToString(digest.Sum(nil))
	return s, nil
}
