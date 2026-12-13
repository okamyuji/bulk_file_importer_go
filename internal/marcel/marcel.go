// Package marcel ファイルの内容と名前から、gemのMarcelと同じMIMEタイプを返す。
package marcel

import (
	"bytes"
	_ "embed"
	"encoding/json/v2"
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
)

// Binary 判定できないファイルの型。
const Binary = "application/octet-stream"

// regexWindow 正規表現の規則が調べる範囲。
const regexWindow = 256

//go:embed tables.json
var tablesJSON []byte

type rule struct {
	Offset []int `json:"offset"`
	// tables.jsonではバイト列が逆順に並ぶ。
	Bytes    []byte `json:"bytes"`
	Regex    string `json:"regex"`
	Children []rule `json:"children"`
	pattern  *regexp.Regexp
}

type magic struct {
	Type  string `json:"type"`
	Rules []rule `json:"rules"`
}

type database struct {
	Extensions map[string]string   `json:"extensions"`
	Parents    map[string][]string `json:"parents"`
	Magic      []magic             `json:"magic"`
	// window どの規則の判定にも足りる、先頭からの長さ。
	window int
}

var tables = load()

func load() *database {
	db := &database{}
	if err := json.Unmarshal(tablesJSON, db); err != nil {
		panic(err)
	}
	for _, m := range db.Magic {
		db.prepare(m.Rules)
	}
	return db
}

func (db *database) prepare(rules []rule) {
	for i := range rules {
		r := &rules[i]
		slices.Reverse(r.Bytes)
		need := len(r.Bytes)
		if r.Regex != "" {
			r.pattern = regexp.MustCompile(strings.ReplaceAll(r.Regex, `\u0000`, `\x00`))
			need = regexWindow
		}
		db.window = max(db.window, slices.Max(r.Offset)+need)
		db.prepare(r.Children)
	}
}

func matchAny(head []byte, rules []rule) bool {
	return slices.ContainsFunc(rules, func(r rule) bool {
		return r.match(head) && (r.Children == nil || matchAny(head, r.Children))
	})
}

func (r rule) match(head []byte) bool {
	begin, end := r.Offset[0], r.Offset[len(r.Offset)-1]
	data := head[min(begin, len(head)):]
	switch {
	case r.pattern != nil:
		return r.pattern.Match(data[:min(regexWindow, len(data))])
	case r.Bytes == nil:
		return false
	case len(r.Offset) == 2:
		return bytes.Contains(data[:min(end-begin+len(r.Bytes), len(data))], r.Bytes)
	}
	return bytes.HasPrefix(data, r.Bytes)
}

func (db *database) isChild(child, parent string) bool {
	return child == parent || slices.ContainsFunc(db.Parents[child], func(p string) bool { return db.isChild(p, parent) })
}

// TypeFor 内容の判定を優先し、名前の拡張子がその下位の型を示すときだけ拡張子の型を使う。
func TypeFor(r io.ReadSeeker, name string) (string, error) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	head := make([]byte, tables.window)
	n, err := io.ReadFull(r, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	var candidates []string
	if i := slices.IndexFunc(tables.Magic, func(m magic) bool { return matchAny(head[:n], m.Rules) }); i >= 0 {
		candidates = append(candidates, strings.ToLower(tables.Magic[i].Type))
	}
	ext := strings.TrimPrefix(strings.ToLower(rubycompat.Extname(name)), ".")
	if t, ok := tables.Extensions[ext]; ok {
		candidates = append(candidates, strings.ToLower(t))
	}
	candidates = append(candidates, Binary)
	best := candidates[0]
	for _, c := range candidates[1:] {
		if tables.isChild(c, best) {
			best = c
		}
	}
	return best, nil
}
