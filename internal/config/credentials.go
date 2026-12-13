package config

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
)

var (
	errCredentials = errors.New("RAILS_MASTER_KEYで復号できません")
	// 使うのは最上位の1項目だけなので、YAMLとして解析せず行の形で探す。
	// YAMLの別の書き方を鍵と読み違えないように、Railsが作る英数字の鍵だけを受け付ける。
	secretLine = regexp.MustCompile(`(?m)^secret_key_base:[ \t]+([0-9A-Za-z]{30,}|"[0-9A-Za-z]{30,}"|'[0-9A-Za-z]{30,}')[ \t]*(?:[ \t]#.*)?\r?$`)
)

func readCredentials(body, masterKey string) (string, error) {
	key, err := hex.DecodeString(strings.TrimSpace(masterKey))
	if err != nil {
		return "", errCredentials
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", errCredentials
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return "", errCredentials
	}
	parts := strings.Split(strings.TrimSpace(body), "--")
	if len(parts) != 3 {
		return "", errCredentials
	}
	var dec [3][]byte
	for i, p := range parts {
		if dec[i], err = base64.StdEncoding.DecodeString(p); err != nil {
			return "", errCredentials
		}
	}
	if len(dec[1]) != aead.NonceSize() {
		return "", errCredentials
	}
	plain, err := aead.Open(nil, dec[1], append(dec[0], dec[2]...), nil)
	if err != nil {
		return "", errCredentials
	}
	yaml, ok := unmarshalString(plain)
	if !ok {
		return "", errCredentials
	}
	m := secretLine.FindSubmatch(yaml)
	if m == nil {
		return "", errors.New("secret_key_baseが30文字以上の英数字ではありません")
	}
	return strings.Trim(string(m[1]), `"'`), nil
}

// unmarshalString RubyのMarshalが書いた文字列の中身を返す。エンコーディングの印Iは付かないことがある。
func unmarshalString(b []byte) ([]byte, bool) {
	b, ok := bytes.CutPrefix(b, []byte("\x04\b"))
	b, quoted := bytes.CutPrefix(bytes.TrimPrefix(b, []byte("I")), []byte(`"`))
	if !ok || !quoted || len(b) == 0 {
		return nil, false
	}
	// 長さは5を足した1バイトか、1から4のバイト数とそれに続くリトルエンディアンの整数。
	n, b := int(int8(b[0]))-5, b[1:]
	if n < 0 {
		width := n + 5
		if width < 1 || width > len(b) {
			return nil, false
		}
		n = 0
		for i, c := range b[:width] {
			n |= int(c) << (8 * i)
		}
		b = b[width:]
	}
	if n > len(b) {
		return nil, false
	}
	return b[:n], true
}
