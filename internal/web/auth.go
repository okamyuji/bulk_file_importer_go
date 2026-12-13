package web

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/okamyuji/bulk_file_importer_go/internal/audit"
	"github.com/okamyuji/bulk_file_importer_go/internal/jwt"
	"github.com/okamyuji/bulk_file_importer_go/internal/railsfmt"
	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
	"github.com/okamyuji/bulk_file_importer_go/internal/store"
)

const (
	bcryptCost     = 12
	maxBcryptBytes = 72
	maxReasons     = 3

	signInRequired = "You need to sign in or sign up before continuing."
	badCredentials = "Invalid email or password."
	passwordAlert  = "You can't access this page without coming from a password reset email. If you do come from a password reset email, please make sure you used the full URL provided."
)

type userJSON struct {
	ID    *int64  `json:"id"`
	Email string  `json:"email"`
	Name  *string `json:"name"`
}

type sessionJSON struct {
	User  userJSON `json:"user"`
	Token *string  `json:"token"`
}

func presentUser(u *store.User) userJSON { return userJSON{&u.ID, u.Email, &u.Name} }

// unauthorized 認証の失敗。messageが空なら認証情報がなかったことを表す。
type unauthorized string

func (e unauthorized) Error() string { return string(e) }

// bearer Authorizationヘッダーのトークン。形が違えば空になる。
func bearer(r *http.Request) string {
	if f := strings.Fields(r.Header.Get("Authorization")); len(f) > 1 && f[0] == "Bearer" {
		return f[1]
	}
	return ""
}

// audience JWT-AUDヘッダーの値。移植元は空のヘッダーとヘッダーなしを区別するため、なければnilを返す。
func audience(r *http.Request) any {
	if v := r.Header.Values("JWT-AUD"); len(v) > 0 {
		return v[0]
	}
	return nil
}

func subject(c jwt.Claims) int64 {
	switch v := c["sub"].(type) {
	case string:
		return recordID(v)
	case float64:
		return int64(v)
	case json.Number:
		return recordID(v.String())
	}
	return 0
}

// currentUser トークンの利用者を返す。トークンがないか使えなければunauthorizedを返す。
func (s *Server) currentUser(q *request) (*store.User, error) {
	token := bearer(q.Request)
	if token == "" {
		return nil, unauthorized(signInRequired)
	}
	claims, err := jwt.Decode(s.config.JWTSecret, token, time.Now())
	if err != nil {
		return nil, unauthorized(err.Error())
	}
	if claims["scp"] != "user" {
		return nil, unauthorized("wrong scope")
	}
	if claims["aud"] != audience(q.Request) {
		return nil, unauthorized("wrong aud")
	}
	user, err := s.db.UserByID(q.Context(), subject(claims))
	if errors.Is(err, store.ErrNotFound) {
		return nil, unauthorized("nil user")
	}
	if err != nil {
		return nil, err
	}
	revoked, err := s.db.TokenRevoked(q.Context(), claims.JTI())
	if err != nil {
		return nil, err
	}
	if revoked {
		return nil, unauthorized("revoked token")
	}
	return &user, nil
}

// authenticated トークンを確かめてから処理に渡す。
func (s *Server) authenticated(next handler) handler {
	return func(q *request) (*response, error) {
		format, varies, err := q.negotiate()
		if err != nil {
			return nil, err
		}
		user, err := s.currentUser(q)
		if e, ok := errors.AsType[unauthorized](err); ok {
			return unauthorizedResponse(format, string(e)), nil
		}
		if err != nil {
			return nil, err
		}
		q.user = user
		audit.From(q.Context()).UserID = user.ID
		resp, err := next(q)
		if resp != nil {
			resp.varies = varies
		}
		return resp, err
	}
}

func unauthorizedResponse(format mimeType, message string) *response {
	resp := &response{status: http.StatusUnauthorized, contentType: cmp.Or(format.name, formatHTML.name) + "; charset=utf-8", body: []byte(message), cached: true}
	switch format {
	case formatJSON:
		resp.body = railsfmt.JSON(map[string]string{"error": message})
	case formatYAML:
		resp.body = fmt.Appendf(nil, "---\n:error: %s\n", message)
	case formatXML:
		resp.body = fmt.Appendf(nil, "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<errors>\n  <error>%s</error>\n</errors>\n", message)
	}
	return resp
}

// modernOnly 古いブラウザを断る。
func (s *Server) modernOnly(next handler) handler {
	return func(q *request) (*response, error) {
		if !outdatedBrowser(q.UserAgent()) {
			return next(q)
		}
		body, err := os.ReadFile(filepath.Join(s.config.PublicDir, "406-unsupported-browser.html"))
		if err != nil {
			return nil, err
		}
		return &response{status: http.StatusNotAcceptable, contentType: "text/html; charset=utf-8", body: body, controller: true, cached: true}, nil
	}
}

func (s *Server) me(q *request) (*response, error) {
	return jsonResponse(http.StatusOK, presentUser(q.user)), nil
}

func bcryptInput(password string) []byte {
	return []byte(password[:min(len(password), maxBcryptBytes)])
}

func (s *Server) signUp(q *request) (*response, error) {
	input, _ := q.params["user"].(map[string]any)
	permitted := map[string]any{}
	for _, key := range []string{"email", "password", "password_confirmation", "name"} {
		v, ok := input[key]
		if !ok {
			continue
		}
		switch v.(type) {
		case nil, string, bool, json.Number:
			permitted[key] = v
		}
	}
	if len(permitted) == 0 {
		return nil, statusError(http.StatusBadRequest)
	}
	ctx := q.Context()
	form := newUserForm(permitted)
	var lookupErr error
	errs := form.validate(func(email string) bool {
		u, err := s.db.UserByEmail(ctx, email)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			lookupErr = err
		}
		return err == nil && u.Email == email
	})
	if lookupErr != nil {
		return nil, lookupErr
	}
	if len(errs) > 0 {
		return s.rejectSignUp(q, errs), nil
	}
	hash, err := bcrypt.GenerateFromPassword(bcryptInput(form.password), bcryptCost)
	if err != nil {
		return nil, err
	}
	user, err := s.db.CreateUser(ctx, store.User{Email: form.email, Name: form.name, EncryptedPassword: string(hash)})
	if store.IsDuplicate(err) {
		return s.rejectSignUp(q, fieldErrors{{"email", "has already been taken"}}), nil
	}
	if err != nil {
		return nil, err
	}
	audit.From(ctx).UserID = user.ID
	s.log.Event(ctx, "auth.sign_up", "provider", "password")
	return s.signedIn(http.StatusCreated, &user, nil), nil
}

func (s *Server) rejectSignUp(q *request, errs fieldErrors) *response {
	reasons := errs.attributes()
	s.log.Event(q.Context(), "auth.sign_up_failure", "reasons", reasons[:min(len(reasons), maxReasons)])
	return invalidResponse(errs.messages())
}

func invalidResponse(details []string) *response {
	return jsonResponse(http.StatusUnprocessableEntity, struct {
		Error   string   `json:"error"`
		Details []string `json:"details"`
	}{"invalid", details})
}

// signedIn トークンを発行し、本文とヘッダーの両方で返す。
func (s *Server) signedIn(status int, u *store.User, aud any) *response {
	token := jwt.Issue(s.config.JWTSecret, u.ID, aud, time.Now())
	return jsonResponse(status, sessionJSON{presentUser(u), &token}).set("Authorization", "Bearer "+token)
}

func (s *Server) signIn(q *request) (*response, error) {
	// 移植元のJWTの部品は、拡張子つきの経路ではトークンを発行せず、送られたトークンをパスワードより先に確かめる。
	issues := q.path == "/api/v1/sessions"
	check := s.checkPassword
	if !issues && bearer(q.Request) != "" {
		check = s.currentUser
	}
	user, err := check(q)
	if e, ok := errors.AsType[unauthorized](err); ok {
		return s.rejectSignIn(q, string(e)), nil
	}
	if e, ok := errors.AsType[badPassword](err); ok {
		return s.rejectSignIn(q, badCredentials, string(e)), nil
	}
	if err != nil {
		return nil, err
	}
	audit.From(q.Context()).UserID = user.ID
	s.log.Event(q.Context(), "auth.sign_in_success", "method", "password")
	if !issues {
		return jsonResponse(http.StatusOK, sessionJSON{User: presentUser(user)}), nil
	}
	return s.signedIn(http.StatusOK, user, audience(q.Request)), nil
}

// badPassword メールアドレスかパスワードが違う。値は監査ログに残す理由。
type badPassword string

func (e badPassword) Error() string { return string(e) }

func (s *Server) checkPassword(q *request) (*store.User, error) {
	input, _ := q.params["user"].(map[string]any)
	if input["email"] == nil || input["email"] == false || strings.TrimSpace(scalarText(input["email"])) == "" && isScalar(input["email"]) {
		return nil, unauthorized(signInRequired)
	}
	user, err := s.db.UserByEmail(q.Context(), normalizeEmail(scalarText(input["email"])))
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	if err != nil || !present(input["password"]) {
		return nil, badPassword("not_found_in_database")
	}
	password := scalarText(input["password"])
	// bcryptはNULを挟んで繰り返したパスワードを元のパスワードと同じに扱う。
	if strings.Contains(password, "\x00") || bcrypt.CompareHashAndPassword([]byte(user.EncryptedPassword), bcryptInput(password)) != nil {
		return nil, badPassword("invalid")
	}
	return &user, nil
}

func (s *Server) rejectSignIn(q *request, message string, reasons ...string) *response {
	s.log.Event(q.Context(), "auth.sign_in_failure", "reasons", append([]string{}, reasons...))
	return unauthorizedResponse(s.deviseFormat(q), message)
}

// present Object#present?と同じ判定をする。
func present(v any) bool {
	switch v := v.(type) {
	case nil:
		return false
	case bool:
		return v
	case string:
		return !rubycompat.Blank(v)
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	}
	return true
}

func isScalar(v any) bool {
	switch v.(type) {
	case string, bool, json.Number:
		return true
	}
	return false
}

func (s *Server) deviseFormat(q *request) mimeType {
	format, _, _ := q.negotiate()
	return format
}

func (s *Server) newSession(q *request) (*response, error) {
	resp := jsonResponse(http.StatusOK, sessionJSON{})
	_, err := s.currentUser(q)
	if _, ok := errors.AsType[unauthorized](err); ok {
		return resp, nil
	}
	if err != nil {
		return nil, err
	}
	return resp, s.setSession(resp, map[string]any{"session_id": sessionID()})
}

func sessionID() string {
	id := make([]byte, 16)
	rand.Read(id)
	return hex.EncodeToString(id)
}

func (s *Server) setSession(resp *response, session any) error {
	value, err := s.session.Seal(railsfmt.HTMLSafeJSON(session))
	if err != nil {
		return err
	}
	attributes := "; path=/; "
	if s.config.Production {
		attributes += "secure; "
	}
	resp.set("Set-Cookie", sessionCookie+"="+value+attributes+"httponly; samesite=lax")
	return nil
}

func (s *Server) signOut(q *request) (*response, error) {
	resp := &response{status: http.StatusUnauthorized, contentType: "text/html", controller: true, cached: true}
	token := bearer(q.Request)
	if token == "" {
		return resp, nil
	}
	claims, err := jwt.Decode(s.config.JWTSecret, token, time.Now())
	// 期限切れのトークンはすでに使えないので、サインアウト済みとして扱う。
	if err != nil && !errors.Is(err, jwt.ErrExpired) {
		return resp, nil
	}
	if err == nil {
		audit.From(q.Context()).UserID = subject(claims)
		if err := s.db.RevokeToken(q.Context(), claims.JTI(), claims.Exp()); err != nil {
			return nil, err
		}
	}
	s.log.Event(q.Context(), "auth.sign_out")
	return &response{status: http.StatusNoContent, controller: true, cached: true}, nil
}

// editPassword 再設定の画面は持たない。トークンがなければログインへ戻す。
func (s *Server) editPassword(q *request) (*response, error) {
	if v := q.params["reset_password_token"]; v != nil && v != "" {
		return nil, statusError(http.StatusNotAcceptable)
	}
	scheme := "http"
	if s.config.Production {
		scheme = "https"
	}
	resp := &response{status: http.StatusFound, contentType: "text/html; charset=utf-8", controller: true, cached: true}
	resp.set("Location", scheme+"://"+q.Host+"/api/v1/sessions")
	type flash struct {
		Discard []string          `json:"discard"`
		Flashes map[string]string `json:"flashes"`
	}
	return resp, s.setSession(resp, struct {
		ID    string `json:"session_id"`
		Flash flash  `json:"flash"`
	}{sessionID(), flash{[]string{}, map[string]string{"alert": passwordAlert}}})
}
