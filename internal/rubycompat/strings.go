// Package rubycompat Rubyの文字列、日付、数値の解釈をGoで再現する。
//
// 行のidempotency_keyは解釈後の値から計算するため、解釈がずれると再取り込みで行が重複する。
package rubycompat

import (
	"fmt"
	"strings"
	"unicode"
)

const stripSet = "\x00\t\n\v\f\r "

// Strip String#strip と同じく、ASCIIの空白とNULだけを両端から除く。
func Strip(s string) string { return strings.Trim(s, stripSet) }

// Blank String#blank? と同じく、Unicodeの空白だけの文字列も空とみなす。
func Blank(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return !unicode.IsSpace(r) }) < 0
}

var inspectEscapes = map[rune]string{
	'"': `\"`, '\\': `\\`, '\n': `\n`, '\t': `\t`, '\r': `\r`, 0x1b: `\e`, '\a': `\a`, '\b': `\b`, '\v': `\v`, '\f': `\f`,
}

// Inspect String#inspect と同じ表記を返す。
func Inspect(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	rs := []rune(s)
	for i, r := range rs {
		esc, special := inspectEscapes[r]
		switch {
		case special:
			b.WriteString(esc)
		case r == '#' && i+1 < len(rs) && strings.ContainsRune("{$@", rs[i+1]):
			b.WriteString(`\#`)
		case printable(r):
			b.WriteRune(r)
		case r > 0xffff:
			fmt.Fprintf(&b, `\u{%X}`, r)
		default:
			fmt.Fprintf(&b, `\u%04X`, r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// printable Onigmoの[[:print:]]。書式文字と私用領域を含み、行区切りと段落区切りは含まない。
func printable(r rune) bool {
	return unicode.IsGraphic(r) && r != 0x2028 && r != 0x2029 || unicode.In(r, unicode.Cf, unicode.Co)
}

// Extname File.extname と同じく、先頭のドットだけの名前には拡張子が無いとみなす。
func Extname(path string) string {
	base := strings.TrimRight(path, "/")
	base = strings.TrimLeft(base[strings.LastIndexByte(base, '/')+1:], ".")
	if i := strings.LastIndexByte(base, '.'); i != -1 {
		return base[i:]
	}
	return ""
}
