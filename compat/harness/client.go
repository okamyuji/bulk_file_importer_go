package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/okamyuji/bulk_file_importer_go/internal/railscookie"
)

// H リクエストヘッダー。
type H map[string]string

type client struct {
	base string
	out  io.Writer
	http *http.Client
	vars map[string]string
}

func newClient(base string, out io.Writer) *client {
	return &client{base: base, out: out, vars: map[string]string{}, http: &http.Client{
		Transport:     &http.Transport{DisableCompression: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       60 * time.Second,
	}}
}

// do 1件送り、正規化した応答を書き出して生の応答を返す。
func (c *client) do(name, method, path string, h H, body string) (*http.Response, string) {
	req, err := http.NewRequest(method, c.base+path, strings.NewReader(body))
	if err != nil {
		panic(err)
	}
	if body == "" {
		req.Body, req.ContentLength = http.NoBody, 0
	}
	req.Header.Set("User-Agent", "compat")
	req.Host = req.URL.Host
	for k, v := range h {
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	res, err := c.http.Do(req)
	if err != nil {
		fmt.Fprintf(c.out, "### %s\n%s %s\ntransport error\n\n", name, method, path)
		return nil, ""
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		panic(err)
	}
	text := string(raw)
	shown := normalize(text)
	fmt.Fprintf(c.out, "### %s\n%s %s\n%d\n", name, method, path, res.StatusCode)
	var lines []string
	for k, vs := range res.Header {
		for _, v := range vs {
			k := strings.ToLower(k)
			switch k {
			case "date":
				continue
			case "last-modified":
				v = "<date>"
			case "x-runtime":
				v = "<float>"
			case "etag":
				if shown != text {
					v = regexp.MustCompile(`[0-9a-f]{32}`).ReplaceAllString(v, "<md5>")
				}
			case "content-length":
				if shown != text {
					v = "<varies>"
				}
			case "set-cookie":
				v = openCookie(v)
			default:
				v = normalize(strings.ReplaceAll(v, req.Host, "<host>"))
			}
			lines = append(lines, k+": "+v)
		}
	}
	slices.Sort(lines)
	fmt.Fprintf(c.out, "%s\n\n%s\n\n", strings.Join(lines, "\n"), shown)
	return res, text
}

func (c *client) json(name, method, path, token string, body string) (*http.Response, string) {
	h := H{"Accept": "application/json"}
	if body != "" {
		h["Content-Type"] = "application/json"
	}
	if token != "" {
		h["Authorization"] = "Bearer " + token
	}
	return c.do(name, method, path, h, body)
}

type part struct{ name, file, contentType, body string }

func form(parts ...part) (contentType, body string) {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for _, p := range parts {
		h := textproto.MIMEHeader{}
		disposition := `form-data; name="` + p.name + `"`
		if p.file != "" {
			disposition += `; filename="` + p.file + `"`
		}
		h.Set("Content-Disposition", disposition)
		if p.contentType != "" {
			h.Set("Content-Type", p.contentType)
		}
		pw, _ := w.CreatePart(h)
		io.WriteString(pw, p.body)
	}
	w.Close()
	return w.FormDataContentType(), b.String()
}

func (c *client) upload(name, token string, parts ...part) string {
	ct, body := form(parts...)
	_, text := c.do(name, "POST", "/api/v1/file_imports", H{"Accept": "application/json", "Content-Type": ct, "Authorization": "Bearer " + token}, body)
	var v struct{ Data struct{ ID int64 } }
	json.Unmarshal([]byte(text), &v)
	return fmt.Sprint(v.Data.ID)
}

var (
	jwtRe  = regexp.MustCompile(`eyJ[\w-]+\.[\w-]+\.[\w-]+`)
	uuidRe = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	timeRe = regexp.MustCompile(`20\d\d-\d\d-\d\d([T ])\d\d:\d\d:\d\d(\.\d+)?(Z| UTC)?`)
	idemRe = regexp.MustCompile(`("idempotency_key": ?|"idempotency_prefix":)"[0-9a-f]+"`)
)

func normalize(s string) string {
	if !utf8.ValidString(s) {
		return digest(s)
	}
	s = jwtRe.ReplaceAllStringFunc(s, describeJWT)
	s = uuidRe.ReplaceAllString(s, "<uuid>")
	s = timeRe.ReplaceAllStringFunc(s, func(t string) string {
		return regexp.MustCompile(`\d`).ReplaceAllString(t, "9")
	})
	s = idemRe.ReplaceAllString(s, `$1"<hex>"`)
	if len(s) > 20000 {
		return digest(s)
	}
	return s
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return fmt.Sprintf("<%d bytes sha256=%s>", len(s), hex.EncodeToString(sum[:]))
}

var (
	cookieRe  = regexp.MustCompile(`^(_bulk_file_importer_session)=([^;]+)`)
	sessionRe = regexp.MustCompile(`"session_id":"[0-9a-f]{32}"`)
)

func openCookie(v string) string {
	m := cookieRe.FindStringSubmatch(v)
	if m == nil {
		return v
	}
	plain, err := railscookie.New(os.Getenv("SECRET_KEY_BASE"), m[1]).Open(m[2])
	if err != nil {
		return "cannot open " + v
	}
	return cookieRe.ReplaceAllLiteralString(v, m[1]+"="+sessionRe.ReplaceAllString(string(plain), `"session_id":"<hex>"`))
}

func describeJWT(t string) string {
	p := strings.Split(t, ".")
	head, _ := base64.RawURLEncoding.DecodeString(p[0])
	body, _ := base64.RawURLEncoding.DecodeString(p[1])
	claims := map[string]any{}
	json.Unmarshal(body, &claims)
	if iat, ok := claims["iat"].(float64); ok {
		if exp, ok := claims["exp"].(float64); ok {
			claims["exp"] = fmt.Sprintf("iat+%d", int64(exp-iat))
		}
		claims["iat"] = "<now>"
	}
	if jti, ok := claims["jti"].(string); ok {
		claims["jti"] = uuidRe.ReplaceAllString(jti, "<uuid>")
	}
	order := regexp.MustCompile(`"(\w+)":`).FindAllStringSubmatch(string(body), -1)
	var keys []string
	for _, m := range order {
		keys = append(keys, m[1])
	}
	b, _ := json.Marshal(claims)
	return fmt.Sprintf("<jwt %s keys=%s %s>", head, strings.Join(keys, ","), b)
}
