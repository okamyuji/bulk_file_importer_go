package main

import (
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"slices"
)

var (
	formatPaths = []string{"/", "/login", "/up", "/up/", "//up", "/up.json", "/up.xml", "/up.foo", "/UP", "/nope.json", "/nope.png", "/.json", "/a.", "/a.b/c",
		"/a%00b", "/%ff", "/%ff.json", "/x?format=json", "/up?format=json", "/api", "/api/", "/api/v1", "/api/v1/nope", "/api/v1/nope.yaml", "/api/v1/nope?format=xml",
		"/api/v1/me", "/api/v1/me/", "//api//v1//me", "/api/v1/me.xml", "/api/v1/me.a.b", "/api/v1/me.", "/api/v1/me?format=xml", "/api/v1/%ff",
		"/api/v1/file_imports/1", "/api/v1/file_imports/%ff", "/api/v1/file_imports/1.x/retry", "/api/v1/file_imports/%ff/retry", "/api/v1/password/new.yaml",
		"/cable", "//cable", "/cablex", "/rails", "/rails/x"}
	formatAccepts = []string{"", "*/*", "application/json", "text/html", "application/xml", "application/x-yaml", "image/png", "bogus", "foo/bar", "text/*",
		"text/html;q=0.1, application/json", "application/xml, text/html"}
)

// runFormats 経路とAcceptの組み合わせごとに、応答の形式を1行で書き出す。
func runFormats(c *client) {
	fmt.Fprintln(c.out, "### formats")
	for _, method := range []string{"GET", "HEAD", "POST"} {
		for _, path := range formatPaths {
			for _, accept := range formatAccepts {
				c.format(method, path, accept, false)
			}
			c.format(method, path, "", true)
			c.format(method, path, "application/json", true)
		}
	}
}

func (c *client) format(method, path, accept string, xhr bool) {
	req := must(http.NewRequest(method, c.base+path, nil))
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	if xhr {
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
	}
	res := must(c.http.Do(req))
	body := normalize(string(must(io.ReadAll(res.Body))))
	res.Body.Close()
	sum := sha256.Sum256([]byte(body))
	vary := slices.Sorted(slices.Values(res.Header.Values("Vary")))
	fmt.Fprintf(c.out, "%s %s accept=%q xhr=%t: %d %q vary=%q length=%s body=%x\n", method, path, accept, xhr,
		res.StatusCode, res.Header.Get("Content-Type"), vary, res.Header.Get("Content-Length"), sum[:4])
}
