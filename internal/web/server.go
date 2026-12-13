// Package web HTTPのAPI、画面の配信、WebSocketを受け持つ。
package web

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/okamyuji/bulk_file_importer_go/internal/audit"
	"github.com/okamyuji/bulk_file_importer_go/internal/cable"
	"github.com/okamyuji/bulk_file_importer_go/internal/config"
	"github.com/okamyuji/bulk_file_importer_go/internal/jobs"
	"github.com/okamyuji/bulk_file_importer_go/internal/railscookie"
	"github.com/okamyuji/bulk_file_importer_go/internal/railsfmt"
	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
	"github.com/okamyuji/bulk_file_importer_go/internal/uuid"
)

const (
	sessionCookie = "_bulk_file_importer_session"
	maxRequestID  = 255
)

// Server HTTPの要求を処理する。
type Server struct {
	config  config.Config
	db      *store.DB
	jobs    *jobs.Runner
	log     *audit.Logger
	hub     *cable.Hub
	session *railscookie.Jar
	// closing 停止を始めたら閉じる。WebSocketの接続はhttp.Server.Shutdownの対象外なので、自分で終わらせる。
	closing chan struct{}
}

// New 要求を処理するサーバーを作る。
func New(c config.Config, r *jobs.Runner, hub *cable.Hub) *Server {
	return &Server{config: c, db: r.DB, jobs: r, log: r.Log, hub: hub, session: railscookie.New(c.SecretKeyBase, sessionCookie), closing: make(chan struct{})}
}

// statusError 共通のエラー画面で返す失敗。
type statusError int

func (e statusError) Error() string { return http.StatusText(int(e)) }

// request 処理中の1件。
type request struct {
	*http.Request
	w      http.ResponseWriter
	began  time.Time
	path   string
	params params
	// format 経路、クエリ、拡張子で指定された形式。
	format string
	// jsonDefault 指定がなければJSONで答える経路。
	jsonDefault bool
	user        *store.User
}

// response 1件の応答。
type response struct {
	status      int
	contentType string
	body        []byte
	header      http.Header
	// controller コントローラーが返す応答に付くヘッダーを付ける。
	controller bool
	// cached Cache-Controlを付ける。共通のエラー画面には付かない。
	cached bool
	// varies 形式をAcceptで決める応答。
	varies bool
}

func jsonResponse(status int, v any) *response {
	return &response{status: status, contentType: "application/json; charset=utf-8", body: railsfmt.JSON(v), controller: true, cached: true}
}

func (r *response) set(name, value string) *response {
	if r.header == nil {
		r.header = http.Header{}
	}
	r.header.Set(name, value)
	return r
}

type handler func(*request) (*response, error)

var (
	unsafeRequestID = regexp.MustCompile(`[^\w\-@]`)
	repeatedSlashes = regexp.MustCompile(`/{2,}`)
	knownMethods    = []string{"GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "TRACE"}
)

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if oversizedHead(r) {
		w.Header().Set("Connection", "close")
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if !slices.Contains(knownMethods, r.Method) {
		w.WriteHeader(http.StatusNotImplemented)
		return
	}
	if s.cors(w, r) {
		return
	}
	w.Header().Set("Vary", "Origin")
	if s.config.Production {
		w.Header().Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
	}
	if s.static(w, r) {
		return
	}

	id := unsafeRequestID.ReplaceAllString(r.Header.Get("X-Request-Id"), "")
	if len(id) > maxRequestID {
		id = id[:maxRequestID]
	}
	if id == "" {
		id = uuid.New()
	}
	ctx, _ := audit.With(r.Context(), id, "["+id+"] ")
	q := &request{Request: r.WithContext(ctx), w: w, began: time.Now()}
	w.Header().Set("X-Request-Id", id)

	q.path = "/" + strings.Trim(repeatedSlashes.ReplaceAllString(r.URL.Path, "/"), "/")
	if strings.HasPrefix(q.path, "/cable") && s.cable(q) {
		return
	}
	resp, err := s.handle(q)
	if err != nil {
		resp = s.errorPage(q, err)
	}
	q.send(resp)
	if q.path != "/up" {
		s.log.Info(ctx, "%s %s %d in %dms", r.Method, strconv.QuoteToASCII(q.path), resp.status, time.Since(q.began).Milliseconds())
	}
}

func (s *Server) handle(q *request) (resp *response, err error) {
	defer func() {
		if r := recover(); r != nil {
			if r == http.ErrAbortHandler {
				panic(r)
			}
			err = fmt.Errorf("panic: %v\n%s", r, debug.Stack())
		}
	}()
	p, uploads, parseErr := parseParams(q.Request)
	defer func() {
		for _, u := range uploads {
			u.discard()
		}
	}()
	if parseErr != nil && !errors.Is(parseErr, errBadParams) {
		return nil, parseErr
	}
	q.params = p
	q.overrideMethod()
	return s.dispatch(q, parseErr != nil)
}

// dispatch 経路と形式を決めて処理を呼ぶ。badParamsはパラメーターが壊れているかどうか。
func (s *Server) dispatch(q *request, badParams bool) (*response, error) {
	h := s.route(q)
	valid := utf8.ValidString(q.URL.Path)
	if h == nil || !valid {
		q.format = ""
	}
	if q.format == "" {
		q.format = q.params.text("format")
	}
	if q.format == "" && q.jsonDefault {
		q.format = "json"
	}
	// GETは画面用の経路がすべてのパスを受けるため、文字の検査が先になる。
	if h == nil && (valid || q.Method != http.MethodGet && q.Method != http.MethodHead) {
		return nil, statusError(http.StatusNotFound)
	}
	if badParams || !valid {
		return nil, statusError(http.StatusBadRequest)
	}
	return h(q)
}

// overrideMethod フォームの_methodかヘッダーで指定されたメソッドに読み替える。
func (q *request) overrideMethod() {
	if q.Method != http.MethodPost {
		return
	}
	method := strings.ToUpper(q.Header.Get("X-HTTP-Method-Override"))
	if !strings.HasPrefix(q.Header.Get("Content-Type"), "application/json") && q.params.text("_method") != "" {
		method = strings.ToUpper(q.params.text("_method"))
	}
	if slices.Contains(knownMethods, method) {
		q.Method = method
	}
}

func (s *Server) route(q *request) handler {
	method := q.Method
	if method == http.MethodHead {
		method = http.MethodGet
	}
	path, isAPI := strings.CutPrefix(q.path, "/api/v1/")
	if !isAPI {
		return s.pageRoute(q, method)
	}
	path, format, dotted := strings.Cut(path, ".")
	if dotted && (format == "" || strings.ContainsAny(format, "./")) {
		return nil
	}
	q.format = format
	switch method + " " + path {
	case "GET me":
		return s.authenticated(s.me)
	case "GET file_imports":
		return s.authenticated(s.listImports)
	case "POST file_imports":
		return s.authenticated(s.createImport)
	}
	if id, ok := strings.CutPrefix(path, "file_imports/"); ok {
		id, action, _ := strings.Cut(id, "/")
		q.params["id"] = id
		switch method + " " + action {
		case "GET ":
			return s.authenticated(s.showImport)
		case "POST retry":
			return s.authenticated(s.retryImport)
		}
		return nil
	}
	h := s.userRoute(method + " " + path)
	q.jsonDefault = h != nil
	return h
}

func (s *Server) pageRoute(q *request, method string) handler {
	rest := q.path
	if ext := pathpkg.Ext(q.path); len(ext) > 1 && q.path != "/"+ext {
		rest, q.format = strings.TrimSuffix(q.path, ext), ext[1:]
	}
	switch {
	case method != http.MethodGet:
		return nil
	case rest == "/up":
		return s.up
	case strings.HasPrefix(q.path, "/api/"), strings.HasPrefix(q.path, "/cable"), strings.HasPrefix(q.path, "/rails/"):
		return nil
	}
	return s.page
}

// userRoute 利用者の登録とログインの経路。
func (s *Server) userRoute(endpoint string) handler {
	switch endpoint {
	case "POST registrations":
		return s.signUp
	case "GET sessions":
		return s.modernOnly(s.newSession)
	case "POST sessions":
		return s.modernOnly(s.signIn)
	case "DELETE sessions":
		return s.modernOnly(s.signOut)
	case "GET password/edit":
		return s.modernOnly(s.editPassword)
	case "GET password/new":
		return s.modernOnly(always(http.StatusNotAcceptable))
	case "POST password", "PUT password", "PATCH password":
		return s.modernOnly(always(http.StatusUnprocessableEntity))
	case "GET registrations/cancel", "GET registrations/sign_up", "GET registrations/edit", "PUT registrations", "PATCH registrations", "DELETE registrations":
		return always(http.StatusNotFound)
	}
	return nil
}

func always(status int) handler {
	return func(*request) (*response, error) { return nil, statusError(status) }
}

// negotiate 最も優先する形式。候補がなければ空の形式を返す。
func (q *request) negotiate() (mimeType, bool, error) {
	types, varies, err := negotiate(q.Request, q.format)
	return append(types, mimeType{})[0], varies, err
}

// errorPage 共通のエラー画面。
func (s *Server) errorPage(q *request, err error) *response {
	status := http.StatusInternalServerError
	if e, ok := errors.AsType[statusError](err); ok {
		status = int(e)
	} else if errors.Is(err, errInvalidMIME) {
		status = http.StatusNotAcceptable
	} else if errors.Is(err, store.ErrStale) {
		status = http.StatusConflict
	} else if q.Context().Err() == nil {
		s.log.Error(q.Context(), "%s %s: %v", q.Method, strconv.QuoteToASCII(q.path), err)
	}
	format, _, err := q.negotiate()
	if err != nil {
		format = formatHTML
	}
	resp := &response{status: status}
	if q.Method == http.MethodHead {
		resp.contentType = format.name + "; charset=UTF-8"
		return resp
	}
	reason := http.StatusText(status)
	if status == http.StatusUnprocessableEntity {
		reason = "Unprocessable Content"
	}
	switch format {
	case formatJSON:
		resp.contentType = "application/json; charset=UTF-8"
		resp.body = railsfmt.JSON(struct {
			Status int    `json:"status"`
			Error  string `json:"error"`
		}{status, reason})
	case formatXML:
		resp.contentType = "application/xml; charset=UTF-8"
		resp.body = fmt.Appendf(nil, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<hash>\n  <status type=\"integer\">%d</status>\n  <error>%s</error>\n</hash>\n", status, reason)
	case formatYAML:
		resp.contentType = "application/x-yaml; charset=UTF-8"
		resp.body = fmt.Appendf(nil, "---\n:status: %d\n:error: %s\n", status, reason)
	default:
		resp.contentType = "text/html; charset=UTF-8"
		// 専用の画面がない状態コードは本文なしで返す。
		resp.body, _ = os.ReadFile(filepath.Join(s.config.PublicDir, strconv.Itoa(status)+".html"))
	}
	return resp
}

func (q *request) send(resp *response) {
	h := q.w.Header()
	for k, v := range resp.header {
		h[k] = v
	}
	if resp.controller {
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("X-XSS-Protection", "0")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Permitted-Cross-Domain-Policies", "none")
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	}
	if resp.varies {
		h.Set("Vary", "Accept, X-Requested-With, Origin")
		// Acceptのない非同期要求では、Content-Typeも形式の候補になる。
		if isXHR(q.Request) && q.Header.Get("Accept") == "" {
			h.Set("Vary", "Accept, Content-Type, X-Requested-With, Origin")
		}
	}
	status := q.revalidate(resp)
	h.Set("X-Runtime", fmt.Sprintf("%.6f", time.Since(q.began).Seconds()))
	if status == http.StatusNotModified || status == http.StatusNoContent {
		q.w.WriteHeader(status)
		return
	}
	// net/httpが本文から型を推測しないよう、空のときも明示する。
	h["Content-Type"] = nil
	if resp.contentType != "" {
		h.Set("Content-Type", resp.contentType)
	}
	// 移植元はHEADの本文を捨ててから長さを数える。
	if q.Method == http.MethodHead {
		resp.body = nil
	}
	h.Set("Content-Length", strconv.Itoa(len(resp.body)))
	q.w.WriteHeader(status)
	q.w.Write(resp.body)
}

// revalidate キャッシュ用のヘッダーを付け、内容が変わっていなければ304を返す。
func (q *request) revalidate(resp *response) int {
	if !resp.cached {
		return resp.status
	}
	h := q.w.Header()
	h.Set("Cache-Control", "no-cache")
	if resp.status != http.StatusOK && resp.status != http.StatusCreated || len(resp.body) == 0 {
		return resp.status
	}
	sum := sha256.Sum256(resp.body)
	etag := fmt.Sprintf(`W/"%x"`, sum[:16])
	h.Set("ETag", etag)
	h.Set("Cache-Control", "max-age=0, private, must-revalidate")
	if resp.status == http.StatusOK && (q.Method == http.MethodGet || q.Method == http.MethodHead) && matchesETag(q.Header.Get("If-None-Match"), etag) {
		return http.StatusNotModified
	}
	return resp.status
}

func headerHas(h http.Header, name, want string) bool {
	for _, line := range h.Values(name) {
		for token := range strings.SplitSeq(line, ",") {
			if strings.EqualFold(strings.TrimSpace(token), want) {
				return true
			}
		}
	}
	return false
}

func matchesETag(header, etag string) bool {
	for candidate := range strings.SplitSeq(header, ",") {
		if strings.TrimSpace(candidate) == etag {
			return true
		}
	}
	return false
}

func (s *Server) allowedOrigin(origin string) bool {
	return slices.ContainsFunc(s.config.FrontendOrigins, func(allowed string) bool {
		if !strings.Contains(allowed, "://") {
			_, origin, _ := strings.Cut(origin, "://")
			return strings.EqualFold(origin, allowed)
		}
		return strings.EqualFold(origin, allowed)
	})
}

const corsMethods = "GET, POST, PUT, PATCH, DELETE, OPTIONS, HEAD"

// cors 許可したオリジンのヘッダーを付ける。プリフライトならここで応答を終える。
func (s *Server) cors(w http.ResponseWriter, r *http.Request) (done bool) {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	requested := r.Header.Get("Access-Control-Request-Method")
	preflight := r.Method == http.MethodOptions && requested != ""
	allowed := s.allowedOrigin(origin) && (!preflight || slices.Contains(strings.Split(corsMethods, ", "), strings.ToUpper(requested)))
	if allowed {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", origin)
		h.Set("Access-Control-Allow-Methods", corsMethods)
		h.Set("Access-Control-Expose-Headers", "Authorization")
		h.Set("Access-Control-Max-Age", "600")
		h.Set("Access-Control-Allow-Credentials", "true")
		if headers := r.Header.Get("Access-Control-Request-Headers"); preflight && headers != "" {
			h.Set("Access-Control-Allow-Headers", headers)
		}
	}
	if preflight {
		w.WriteHeader(http.StatusOK)
	}
	return preflight
}

func (s *Server) up(q *request) (*response, error) {
	types, varies, err := negotiate(q.Request, q.format)
	if err != nil {
		return nil, err
	}
	served := slices.IndexFunc(types, func(t mimeType) bool { return t == formatHTML || t == formatAny || t == formatJSON })
	if served < 0 {
		return nil, statusError(http.StatusNotAcceptable)
	}
	resp := &response{status: http.StatusOK, contentType: "text/html; charset=utf-8", controller: true, cached: true,
		body: []byte(`<!DOCTYPE html><html><body style="background-color: green"></body></html>`)}
	if types[served] == formatJSON {
		resp = jsonResponse(http.StatusOK, struct {
			Status    string `json:"status"`
			Timestamp string `json:"timestamp"`
		}{"up", time.Now().UTC().Format(time.RFC3339)})
	}
	resp.varies = varies
	return resp, nil
}

// page 画面の入口。どのパスでも同じHTMLを返し、経路は画面側で決める。
func (s *Server) page(q *request) (*response, error) {
	_, varies, err := q.negotiate()
	if err != nil {
		return nil, err
	}
	resp := &response{status: http.StatusOK, contentType: "text/html; charset=utf-8", controller: true, cached: true, varies: varies}
	resp.body, err = os.ReadFile(filepath.Join(s.config.PublicDir, "index.html"))
	if errors.Is(err, os.ErrNotExist) {
		resp.status, resp.contentType = http.StatusServiceUnavailable, "text/plain; charset=utf-8"
		resp.body = []byte("SPA not built. Run: pnpm --dir frontend build")
		return resp, nil
	}
	return resp, err
}

// recordID find(params[:id])と同じく、先頭の数字だけを主キーとして読む。
func recordID(s string) int64 {
	s = rubycompat.Strip(s)
	end := strings.IndexFunc(s, func(r rune) bool { return r < '0' || r > '9' })
	if end >= 0 {
		s = s[:end]
	}
	id, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return id
}

// Serve ctxが終わるまで待ち受け、処理中の要求を終えてから戻る。
func (s *Server) Serve(ctx context.Context, addr string) error {
	srv := &http.Server{Addr: addr, Handler: s, ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 65 * time.Second,
		// Pumaは件数を制限しない。大きさはoversizedHeadで調べる。
		MaxHeaderValueCount: maxHeadersBytes}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	s.log.Info(ctx, "listening on %s", addr)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	close(s.closing)
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	return srv.Shutdown(stop)
}
