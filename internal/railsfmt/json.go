// Package railsfmt Railsが応答、ログ、S3のヘッダーに使う書式をそのまま再現する。
package railsfmt

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"
)

// Time ミリ秒までのUTCで書き出す時刻。
type Time struct{ time.Time }

// MarshalJSON ミリ秒未満を切り捨てる。
func (t Time) MarshalJSON() ([]byte, error) {
	return []byte(`"` + t.UTC().Format("2006-01-02T15:04:05.000Z") + `"`), nil
}

// Float 整数値でも小数点を付ける浮動小数。
type Float float64

// MarshalJSON RubyのFloat#to_sと同じく100を100.0と書く。
func (f Float) MarshalJSON() ([]byte, error) {
	s := strconv.FormatFloat(float64(f), 'f', -1, 64)
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return []byte(s), nil
}

// JSON APIの応答本文。HTMLの特殊文字をエスケープしない。
func JSON(v any) []byte { return encode(v, false) }

// HTMLSafeJSON to_jsonの既定の書式。ログの本文に使う。
func HTMLSafeJSON(v any) []byte { return encode(v, true) }

func encode(v any, html bool) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(html)
	if err := e.Encode(v); err != nil {
		panic(err)
	}
	return unescapeLineSeparators(bytes.TrimSuffix(b.Bytes(), []byte("\n")))
}

// unescapeLineSeparators Goが必ずエスケープするU+2028とU+2029を元の文字に戻す。
func unescapeLineSeparators(b []byte) []byte {
	if !bytes.Contains(b, []byte(`\u202`)) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' {
			out = append(out, b[i])
			continue
		}
		switch {
		case bytes.HasPrefix(b[i:], []byte(`\u2028`)):
			out = append(out, "\u2028"...)
			i += 5
		case bytes.HasPrefix(b[i:], []byte(`\u2029`)):
			out = append(out, "\u2029"...)
			i += 5
		default:
			out = append(out, b[i], b[i+1])
			i++
		}
	}
	return out
}
