// Package railscookie RailsのEncryptedCookieJarと同じ形式でCookieを暗号化する。
package railscookie

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strings"
)

const (
	ivSize  = 12
	tagSize = 16
)

var errInvalid = errors.New("invalid encrypted cookie")

// Jar 1つのCookie名に対する暗号化器。
type Jar struct {
	aead    cipher.AEAD
	purpose string
}

type envelope struct {
	Rails struct {
		Message []byte  `json:"message"`
		Exp     *string `json:"exp"`
		Pur     string  `json:"pur"`
	} `json:"_rails"`
}

// New secret_key_baseから鍵を導出する。
func New(secretKeyBase, cookieName string) *Jar {
	key, err := pbkdf2.Key(sha256.New, secretKeyBase, []byte("authenticated encrypted cookie"), 1000, 32)
	if err != nil {
		panic(err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		panic(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return &Jar{aead: aead, purpose: "cookie." + cookieName}
}

// Seal 平文を暗号化し、Set-Cookieに置ける文字列を返す。
func (j *Jar) Seal(plain []byte) (string, error) {
	var e envelope
	e.Rails.Message, e.Rails.Pur = plain, j.purpose
	body, err := json.Marshal(e)
	if err != nil {
		return "", err
	}
	iv := make([]byte, ivSize)
	rand.Read(iv)
	sealed := j.aead.Seal(nil, iv, body, nil)
	n := len(sealed) - tagSize
	enc := base64.StdEncoding.EncodeToString
	return url.QueryEscape(enc(sealed[:n]) + "--" + enc(iv) + "--" + enc(sealed[n:])), nil
}

// Open Cookieの値を復号する。改ざん、別用途、形式違反はすべてエラーにする。
func (j *Jar) Open(value string) ([]byte, error) {
	raw, err := url.QueryUnescape(value)
	if err != nil {
		return nil, errInvalid
	}
	parts := strings.Split(raw, "--")
	if len(parts) != 3 {
		return nil, errInvalid
	}
	var dec [3][]byte
	for i, p := range parts {
		if dec[i], err = base64.StdEncoding.DecodeString(p); err != nil {
			return nil, errInvalid
		}
	}
	if len(dec[1]) != ivSize {
		return nil, errInvalid
	}
	body, err := j.aead.Open(nil, dec[1], append(dec[0], dec[2]...), nil)
	if err != nil {
		return nil, errInvalid
	}
	var e envelope
	if json.Unmarshal(body, &e) != nil || e.Rails.Pur != j.purpose {
		return nil, errInvalid
	}
	return e.Rails.Message, nil
}
