package jwt

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

const key = "not-a-real-key"

func b64(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }

func signed(header, payload, k string) string {
	u := b64(header) + "." + b64(payload)
	m := hmac.New(sha256.New, []byte(k))
	m.Write([]byte(u))
	return u + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// 文言はruby-jwtとwarden-jwt_authを同じ入力で実行して採った。
func TestDecodeErrorsMatchRuby(t *testing.T) {
	const hs = `{"alg":"HS256"}`
	now := time.Unix(1_800_000_000, 0)
	for name, c := range map[string]struct{ token, want string }{
		"empty":             {"", "Not enough or too many segments"},
		"four segments":     {"a.b.c.d", "Not enough or too many segments"},
		"two segments":      {"a.b", "Invalid base64 encoding"},
		"bad header base64": {"!!!.e30.x", "Invalid base64 encoding"},
		"header not json":   {b64("x") + ".e30.x", "Invalid segment encoding"},
		"header array":      {signed("[1]", "{}", key), "Token header not a JSON object"},
		"payload not json":  {signed(hs, "x", key), "Invalid segment encoding"},
		"payload empty":     {signed(hs, "", key), "Encoded payload is empty"},
		"no alg":            {signed("{}", "{}", key), "Token is missing alg header"},
		"other alg":         {signed(`{"alg":"HS384"}`, "{}", key), "Expected a different algorithm"},
		"none alg":          {signed(`{"alg":"none"}`, "{}", key), "Expected a different algorithm"},
		"bad signature b64": {signed(hs, "{}", key) + "!", "Invalid base64 encoding"},
		"wrong key":         {signed(hs, `{"exp":1}`, "z"), "No verification key available"},
		"expired":           {signed(hs, `{"exp":1}`, key), "Signature has expired"},
		"expires now":       {signed(hs, `{"exp":1800000000}`, key), "Signature has expired"},
		"exp not a number":  {signed(hs, `{"exp":"abc"}`, key), "Signature has expired"},
		"exp null":          {signed(hs, `{"exp":null}`, key), "Signature has expired"},
		"not yet valid":     {signed(hs, `{"nbf":1800000099}`, key), "Signature nbf has not been reached"},
		"no jti":            {signed(hs, `{"sub":"1"}`, key), "Missing jti"},
		"blank jti":         {signed(hs, `{"jti":" "}`, key), "Missing jti"},
	} {
		if _, err := Decode(key, c.token, now); err == nil || err.Error() != c.want {
			t.Errorf("%s: err = %v, want %s", name, err, c.want)
		}
	}
	_, err := Decode(key, signed(hs, `{"exp":1}`, key), now)
	if !errors.Is(err, ErrExpired) {
		t.Errorf("expired token: err = %v, want ErrExpired", err)
	}
}

func TestDecodeAcceptsValidTokens(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for _, payload := range []string{`{"jti":"j","exp":1800000001}`, `{"jti":"j","exp":1800000000.5}`, `{"jti":"j"}`, `{"jti":"j","nbf":1800000000}`} {
		if c, err := Decode(key, signed(`{"alg":"HS256"}`, payload, key), now); err != nil || c.JTI() != "j" {
			t.Errorf("Decode(%s) = %v, %v", payload, c, err)
		}
	}
}

func TestIssueMatchesWarden(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	tok := Issue(key, 7, nil, now)
	parts := strings.Split(tok, ".")
	if h, _ := base64.RawURLEncoding.DecodeString(parts[0]); string(h) != `{"alg":"HS256"}` {
		t.Errorf("header = %s", h)
	}
	p, _ := base64.RawURLEncoding.DecodeString(parts[1])
	if want := `{"sub":"7","scp":"user","aud":null,"iat":1800000000,"exp":1800086400,"jti":"`; !strings.HasPrefix(string(p), want) {
		t.Errorf("payload = %s", p)
	}
	c, err := Decode(key, tok, now)
	if err != nil || c["sub"] != "7" || len(c.JTI()) != 36 || c.Exp().Unix() != 1_800_086_400 {
		t.Errorf("claims = %v, %v", c, err)
	}
	if c, _ := Decode(key, Issue(key, 7, "web", now), now); c["aud"] != "web" {
		t.Errorf("aud = %v", c["aud"])
	}
}
