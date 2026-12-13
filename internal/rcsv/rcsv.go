// Package rcsv Rubyのcsvライブラリと同じ規則でCSVを読む。
package rcsv

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
)

// Mode 引用符の扱い。
type Mode bool

const (
	Strict Mode = false
	// Liberal CSV.parse(liberal_parsing: true) と同じく、引用符の乱れた列も読む。
	Liberal Mode = true
)

// Table 先頭行を見出しとして読んだCSV。空の列はnilで表す。
type Table struct {
	Headers []*string
	Rows    [][]*string
}

// Get 行の列の値を返す。同名の列は最初のものを使う。
func (t Table) Get(row int, header string) *string {
	for i, h := range t.Headers {
		if h != nil && *h == header {
			if i < len(t.Rows[row]) {
				return t.Rows[row][i]
			}
			return nil
		}
	}
	return nil
}

// HasExtra 見出しより後ろの列に空白でない値があるかどうか。
func (t Table) HasExtra(row int) bool {
	fields := t.Rows[row]
	return slices.ContainsFunc(fields[min(len(t.Headers), len(fields)):], func(f *string) bool { return f != nil && !rubycompat.Blank(*f) })
}

// HasUnclosedQuote 閉じ忘れた引用符が後ろの行まで1つの列にまとめたかどうか。Liberalでは引用符が値に残る。
func (t Table) HasUnclosedQuote(row int) bool {
	return slices.ContainsFunc(t.Rows[row], func(f *string) bool {
		return f != nil && strings.HasPrefix(*f, `"`) && strings.Contains(*f, "\n")
	})
}

// MalformedError CSV::MalformedCSVErrorに当たる。
type MalformedError struct {
	Message string
	Line    int
}

func (e *MalformedError) Error() string { return fmt.Sprintf("%s in line %d.", e.Message, e.Line) }

// Parse CSV全体を読む。1行でも壊れていれば、どの行も返さない。
func Parse(s string, mode Mode) (Table, error) {
	var t Table
	first := true
	err := parse(s, mode, func(row []*string) bool {
		if first {
			t.Headers, first = row, false
		} else {
			t.Rows = append(t.Rows, row)
		}
		return true
	})
	if err != nil {
		return Table{}, err
	}
	return t, nil
}

// ParseLine 先頭の1行だけを読む。2行目以降の乱れは無視する。
func ParseLine(s string) ([]*string, error) {
	var line []*string
	err := parse(s, Strict, func(row []*string) bool {
		line = row
		return false
	})
	return line, err
}

func detectRowSeparator(s string) string {
	lf := strings.IndexByte(s, '\n')
	head := s
	if lf >= 0 {
		head = s[:lf]
	}
	cr := strings.IndexByte(head, '\r')
	switch {
	case cr < 0:
		return "\n"
	case cr+1 == lf:
		return "\r\n"
	}
	return "\r"
}

type parser struct {
	rest   string
	rowSep string
	// plain 引用符の外の値に現れない文字。
	plainStop string
	mode      Mode
	line      int
	quoted    bool
	unquoted  bool
}

func parse(s string, mode Mode, emit func([]*string) bool) error {
	p := &parser{rest: s, rowSep: detectRowSeparator(s), mode: mode}
	if !utf8.ValidString(s) {
		n := 0
		for l := range strings.SplitAfterSeq(s, p.rowSep) {
			n++
			if !utf8.ValidString(l) {
				break
			}
		}
		return &MalformedError{"Invalid byte sequence in UTF-8", n}
	}
	p.plainStop = p.rowSep + ","
	if mode == Strict {
		p.plainStop += `"`
	}
	var row []*string
	for {
		value, err := p.column()
		if err != nil {
			return err
		}
		switch {
		case p.skip(","):
			row = append(row, value)
		case p.skip(p.rowSep):
			if len(row) > 0 || value != nil {
				row = append(row, value)
			}
			p.line++
			if !emit(row) {
				return nil
			}
			row = nil
		case p.rest == "":
			if len(row) > 0 || value != nil {
				emit(append(row, value))
			}
			return nil
		default:
			return p.unexpected()
		}
	}
}

func (p *parser) skip(prefix string) bool {
	rest, ok := strings.CutPrefix(p.rest, prefix)
	p.rest = rest
	return ok
}

func (p *parser) span(stop string) string {
	i := strings.IndexAny(p.rest, stop)
	if i < 0 {
		i = len(p.rest)
	}
	head := p.rest[:i]
	p.rest = p.rest[i:]
	return head
}

func (p *parser) quotes() int {
	n := len(p.rest) - len(strings.TrimLeft(p.rest, `"`))
	p.rest = p.rest[n:]
	return n
}

func (p *parser) fail(message string) error {
	p.line++
	return &MalformedError{message, p.line}
}

func (p *parser) lineEnd() string {
	for _, end := range []string{"\r\n", "\n", "\r"} {
		if strings.HasPrefix(p.rest, end) {
			return end
		}
	}
	return ""
}

func (p *parser) unexpected() error {
	end := p.lineEnd()
	switch {
	case p.quoted && p.mode == Liberal && end != "":
		return p.fail("Illegal end-of-line sequence outside of a quoted field <" + rubycompat.Inspect(end) + ">")
	case p.quoted:
		return p.fail("Any value after quoted field isn't allowed")
	case p.unquoted && end != "":
		return p.fail("Unquoted fields do not allow new line <" + rubycompat.Inspect(end) + ">")
	case strings.HasPrefix(p.rest, `"`):
		return p.fail("Illegal quoting")
	}
	return p.fail("New line must be <" + rubycompat.Inspect(p.rowSep) + "> not <" + rubycompat.Inspect(end) + ">")
}

func (p *parser) column() (*string, error) {
	p.quoted, p.unquoted = false, false
	value, err := p.quotedValue()
	if err != nil || p.quoted && p.mode == Strict {
		return value, err
	}
	plain := p.span(p.plainStop)
	if plain == "" {
		return value, nil
	}
	p.unquoted = true
	if value != nil {
		plain = `"` + *value + `"` + plain
	}
	return &plain, nil
}

func (p *parser) quotedValue() (*string, error) {
	n := p.quotes()
	if n == 0 {
		return nil, nil
	}
	p.quoted = true
	if n%2 == 0 {
		return new(strings.Repeat(`"`, (n-2)/2)), nil
	}
	var b strings.Builder
	b.WriteString(strings.Repeat(`"`, n/2))
	for {
		b.WriteString(p.span(`"`))
		n := p.quotes()
		if n == 0 {
			return nil, p.fail("Unclosed quoted field")
		}
		b.WriteString(strings.Repeat(`"`, n/2))
		if n%2 == 1 {
			return new(b.String()), nil
		}
	}
}
