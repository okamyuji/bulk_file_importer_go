package config

import (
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
	// 復号した中身はMarshalで包んだYAML。使うのは最上位の1項目だけなので行の形で探す。
	secretLine = regexp.MustCompile(`(?m)(?:^|\A\x04\x08I"(?s:.{1,5}?))secret_key_base:[ \t]*["']?([^\s"'#]+)`)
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
	m := secretLine.FindSubmatch(plain)
	if m == nil {
		return "", errors.New("secret_key_baseがありません")
	}
	return string(m[1]), nil
}
