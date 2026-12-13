package web

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// staticTypes 配信するファイルの型。OSの設定に左右されないよう、ここで決める。
var staticTypes = map[string]string{
	".html": "text/html", ".js": "text/javascript", ".mjs": "text/javascript", ".css": "text/css", ".json": "application/json",
	".svg": "image/svg+xml", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".ico": "image/vnd.microsoft.icon", ".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf", ".webmanifest": "application/manifest+json",
	".pdf": "application/pdf", ".xml": "application/xml", ".wasm": "application/wasm",
}

// rangeWriter 範囲外の要求への応答を、移植元と同じ本文に差し替える。
type rangeWriter struct {
	http.ResponseWriter
	contentType   string
	unsatisfiable bool
}

func (w *rangeWriter) WriteHeader(status int) {
	h := w.Header()
	h.Del("Accept-Ranges")
	if status == http.StatusRequestedRangeNotSatisfiable {
		const body = "Byte range unsatisfiable\n"
		w.unsatisfiable = true
		h.Del("Cache-Control")
		h.Del("Last-Modified")
		h.Del("X-Content-Type-Options")
		h.Set("Content-Type", w.contentType)
		h.Set("X-Cascade", "pass")
		h.Set("Content-Length", fmt.Sprint(len(body)))
		w.ResponseWriter.WriteHeader(status)
		w.ResponseWriter.Write([]byte(body))
		return
	}
	if status == http.StatusNotModified {
		h.Del("Cache-Control")
		h.Del("Last-Modified")
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *rangeWriter) Write(b []byte) (int, error) {
	if w.unsatisfiable {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

// static 公開ディレクトリにあるファイルを返す。なければfalseを返す。
func (s *Server) static(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead || !utf8.ValidString(r.URL.Path) || strings.Contains(r.URL.Path, "\x00") {
		return false
	}
	name := path.Clean("/" + r.URL.Path)
	for _, candidate := range []string{name, name + ".html", path.Join(name, "index.html")} {
		file, info, err := openRegular(filepath.Join(s.config.PublicDir, filepath.FromSlash(candidate)))
		if err != nil {
			continue
		}
		defer file.Close()
		contentType := cmp.Or(staticTypes[strings.ToLower(path.Ext(candidate))], "text/plain")
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "public, max-age=31556952")
		http.ServeContent(&rangeWriter{ResponseWriter: w, contentType: contentType}, r, "", info.ModTime(), file)
		return true
	}
	return false
}

func openRegular(name string) (*os.File, os.FileInfo, error) {
	file, err := os.Open(name)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("not a regular file")
	}
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	return file, info, nil
}
