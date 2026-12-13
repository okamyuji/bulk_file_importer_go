// Package jwt ruby-jwtとwarden-jwt_authが発行、検証するHS256のトークンを扱う。
package jwt

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/okamyuji/bulk_file_importer_go/internal/rubycompat"
	"github.com/okamyuji/bulk_file_importer_go/internal/uuid"
)

const lifetime = 24 * time.Hour

const encodedHeader = "eyJhbGciOiJIUzI1NiJ9"

// 文言は401の本文としてそのまま利用者に返る。
var (
	ErrExpired      = errors.New("Signature has expired")
	errSegments     = errors.New("Not enough or too many segments")
	errBase64       = errors.New("Invalid base64 encoding")
	errEncoding     = errors.New("Invalid segment encoding")
	errHeaderObject = errors.New("Token header not a JSON object")
	errEmptyPayload = errors.New("Encoded payload is empty")
	errNoAlg        = errors.New("Token is missing alg header")
	errAlg          = errors.New("Expected a different algorithm")
	errSignature    = errors.New("No verification key available")
	errNotBefore    = errors.New("Signature nbf has not been reached")
	errJTI          = errors.New("Missing jti")
)

// Claims 検証済みの中身。
type Claims map[string]any

// JTI トークンの識別子。
func (c Claims) JTI() string { s, _ := c["jti"].(string); return s }

// Exp 失効時刻。なければUNIX時刻の0になる。
func (c Claims) Exp() time.Time {
	f, _ := number(c["exp"])
	return time.Unix(int64(f), 0)
}

func number(v any) (float64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	return f, err == nil
}

func sign(secret, unsigned string) []byte {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(unsigned))
	return m.Sum(nil)
}

// Issue 利用者のトークンを発行する。audが空ならnullにする。
func Issue(secret string, userID int64, aud string, now time.Time) string {
	claims := struct {
		Sub string  `json:"sub"`
		Scp string  `json:"scp"`
		Aud *string `json:"aud"`
		Iat int64   `json:"iat"`
		Exp int64   `json:"exp"`
		Jti string  `json:"jti"`
	}{strconv.FormatInt(userID, 10), "user", nil, now.Unix(), now.Add(lifetime).Unix(), uuid.New()}
	if aud != "" {
		claims.Aud = &aud
	}
	body, err := json.Marshal(claims)
	if err != nil {
		panic(err)
	}
	unsigned := encodedHeader + "." + base64.RawURLEncoding.EncodeToString(body)
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(sign(secret, unsigned))
}

// Decode 署名と期限とjtiを確かめる。
func Decode(secret, token string, now time.Time) (Claims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 && len(parts) != 3 {
		return nil, errSegments
	}
	header, err := decodeSegment(parts[0])
	if err != nil {
		return nil, err
	}
	if len(parts) == 2 {
		return nil, errBase64
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, errBase64
	}
	h, ok := header.(map[string]any)
	if !ok {
		return nil, errHeaderObject
	}
	if h["alg"] == nil {
		return nil, errNoAlg
	}
	if alg, _ := h["alg"].(string); !strings.EqualFold(alg, "HS256") {
		return nil, errAlg
	}
	if !hmac.Equal(signature, sign(secret, parts[0]+"."+parts[1])) {
		return nil, errSignature
	}
	if parts[1] == "" {
		return nil, errEmptyPayload
	}
	payload, err := decodeSegment(parts[1])
	if err != nil {
		return nil, err
	}
	m, ok := payload.(map[string]any)
	if !ok {
		return nil, errEncoding
	}
	return Claims(m), Claims(m).validate(now)
}

func (c Claims) validate(now time.Time) error {
	if exp, present := c["exp"]; present {
		if f, ok := number(exp); !ok || f <= float64(now.Unix()) {
			return ErrExpired
		}
	}
	if nbf, present := c["nbf"]; present {
		if f, ok := number(nbf); ok && f > float64(now.Unix()) {
			return errNotBefore
		}
	}
	if rubycompat.Blank(c.JTI()) {
		return errJTI
	}
	return nil
}

func decodeSegment(s string) (any, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, errBase64
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, errEncoding
	}
	return v, nil
}
