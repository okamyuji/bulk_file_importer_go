package web

import (
	"cmp"
	"errors"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// mimeType 応答の形式。symbolが空なら知らない形式。
type mimeType struct{ symbol, name string }

var (
	formatHTML = mimeType{"html", "text/html"}
	formatJSON = mimeType{"json", "application/json"}
	formatXML  = mimeType{"xml", "application/xml"}
	formatJS   = mimeType{"js", "text/javascript"}
	formatYAML = mimeType{"yaml", "application/x-yaml"}
	formatAny  = mimeType{"*/*", "*/*"}

	// knownTypes extensionsの先頭はsymbolと同じ。移植元のフレームワークが登録する順に並べる。
	knownTypes = []struct {
		mimeType
		extensions, synonyms []string
	}{
		{formatAny, nil, nil},
		{formatHTML, []string{"html", "xhtml"}, []string{"application/xhtml+xml"}},
		{mimeType{"text", "text/plain"}, []string{"text", "txt"}, nil},
		{formatJS, []string{"js"}, []string{"application/javascript", "application/x-javascript"}},
		{mimeType{"css", "text/css"}, []string{"css"}, nil},
		{mimeType{"ics", "text/calendar"}, []string{"ics"}, nil},
		{mimeType{"csv", "text/csv"}, []string{"csv"}, nil},
		{mimeType{"vcf", "text/vcard"}, []string{"vcf"}, nil},
		{mimeType{"vtt", "text/vtt"}, []string{"vtt"}, []string{"vtt"}},
		{mimeType{"md", "text/markdown"}, []string{"md", "markdown"}, nil},
		{mimeType{"png", "image/png"}, []string{"png"}, nil},
		{mimeType{"jpeg", "image/jpeg"}, []string{"jpeg", "jpg", "jpe", "pjpeg"}, nil},
		{mimeType{"gif", "image/gif"}, []string{"gif"}, nil},
		{mimeType{"bmp", "image/bmp"}, []string{"bmp"}, nil},
		{mimeType{"tiff", "image/tiff"}, []string{"tiff", "tif"}, nil},
		{mimeType{"svg", "image/svg+xml"}, []string{"svg"}, nil},
		{mimeType{"webp", "image/webp"}, []string{"webp"}, nil},
		{mimeType{"mpeg", "video/mpeg"}, []string{"mpeg", "mpg", "mpe"}, nil},
		{mimeType{"mp3", "audio/mpeg"}, []string{"mp3", "mp1", "mp2"}, nil},
		{mimeType{"ogg", "audio/ogg"}, []string{"ogg", "oga", "spx", "opus"}, nil},
		{mimeType{"m4a", "audio/aac"}, []string{"m4a", "mpg4", "aac"}, []string{"audio/mp4"}},
		{mimeType{"webm", "video/webm"}, []string{"webm"}, nil},
		{mimeType{"mp4", "video/mp4"}, []string{"mp4", "m4v"}, nil},
		{mimeType{"otf", "font/otf"}, []string{"otf"}, nil},
		{mimeType{"ttf", "font/ttf"}, []string{"ttf"}, nil},
		{mimeType{"woff", "font/woff"}, []string{"woff"}, nil},
		{mimeType{"woff2", "font/woff2"}, []string{"woff2"}, nil},
		{formatXML, []string{"xml"}, []string{"text/xml", "application/x-xml"}},
		{mimeType{"rss", "application/rss+xml"}, []string{"rss"}, nil},
		{mimeType{"atom", "application/atom+xml"}, []string{"atom"}, nil},
		{formatYAML, []string{"yaml", "yml"}, []string{"text/yaml"}},
		{mimeType{"multipart_form", "multipart/form-data"}, []string{"multipart_form"}, nil},
		{mimeType{"url_encoded_form", "application/x-www-form-urlencoded"}, []string{"url_encoded_form"}, nil},
		{formatJSON, []string{"json"}, []string{"text/x-json", "application/jsonrequest", "application/problem+json"}},
		{mimeType{"pdf", "application/pdf"}, []string{"pdf"}, nil},
		{mimeType{"zip", "application/zip"}, []string{"zip"}, nil},
		{mimeType{"gzip", "application/gzip"}, []string{"gzip", "gz"}, []string{"application/x-gzip"}},
	}

	errInvalidMIME = errors.New("invalid MIME type")
	// browserLike ブラウザが送るAcceptは信用せず、HTMLとして扱う。
	browserLike = regexp.MustCompile(`,\s*\*/\*|\*/\*\s*,`)
	mimeSyntax  = regexp.MustCompile(`^(?:\*/\*|[a-zA-Z0-9][a-zA-Z0-9!#$&^_.+-]{0,126}/(?:\*|[a-zA-Z0-9][a-zA-Z0-9!#$&^_.+-]{0,126}))(?:\s*;\s*[^;]+)*$`)
)

func lookupMIME(name string) mimeType {
	name, _, _ = strings.Cut(name, ";")
	name = strings.ToLower(strings.TrimSpace(name))
	// 登録済みの型をすべて候補にする指定で、先頭はHTMLになる。
	if name == "text/*" || name == "application/*" {
		return formatHTML
	}
	for _, t := range knownTypes {
		if t.name == name || slices.Contains(t.synonyms, name) {
			return t.mimeType
		}
	}
	return mimeType{}
}

func byExtension(ext string) mimeType {
	for _, t := range knownTypes {
		if slices.Contains(t.extensions, ext) {
			return t.mimeType
		}
	}
	return mimeType{}
}

// parseAccept 品質の高い順に並べる。
func parseAccept(accept string) ([]mimeType, error) {
	type item struct {
		mimeType
		q float64
	}
	var items []item
	for part := range strings.SplitSeq(accept, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !mimeSyntax.MatchString(part) {
			return nil, errInvalidMIME
		}
		q := 1.0
		if _, v, ok := strings.Cut(part, "q="); ok {
			v, _, _ = strings.Cut(v, ";")
			q, _ = strconv.ParseFloat(strings.TrimSpace(v), 64)
		}
		items = append(items, item{lookupMIME(part), q})
	}
	slices.SortStableFunc(items, func(a, b item) int { return cmp.Compare(b.q, a.q) })
	var types []mimeType
	for _, i := range items {
		if i.symbol != "" {
			types = append(types, i.mimeType)
		}
	}
	return types, nil
}

func isXHR(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("X-Requested-With"), "XMLHttpRequest")
}

// negotiate 応答の形式の候補を優先順に返す。経路やクエリの指定、Accept、拡張子の順に使う。
// variesは経路やクエリの指定がなく、要求のヘッダーで応答が変わるかどうか。
func negotiate(r *http.Request, explicit string) (types []mimeType, varies bool, err error) {
	if explicit != "" {
		return []mimeType{byExtension(explicit)}, false, nil
	}
	accept := r.Header.Get("Accept")
	xhr := isXHR(r)
	if xhr {
		accept = cmp.Or(accept, r.Header.Get("Content-Type"))
	}
	if accept != "" && (xhr || !browserLike.MatchString(accept)) {
		types, err := parseAccept(accept)
		return types, true, err
	}
	if ext := path.Ext(r.URL.Path); ext != "" {
		if t := byExtension(ext[1:]); t.symbol != "" {
			return []mimeType{t}, true, nil
		}
	}
	if xhr {
		return []mimeType{formatJS}, true, nil
	}
	return []mimeType{formatHTML}, true, nil
}
