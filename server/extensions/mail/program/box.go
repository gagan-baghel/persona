package program

import (
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"errors"
)

// The host rewraps only Mail credentials for stdio. The manager key never
// leaves the manager and historical ciphertext never enters extension storage.
type sessionBox struct{ cipher.AEAD }

func newBox(key []byte) (sessionBox, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return sessionBox{}, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	return sessionBox{aead}, err
}

func (b sessionBox) Seal(s string) (string, error) {
	return base64.StdEncoding.EncodeToString(b.AEAD.Seal(nil, nil, []byte(s), nil)), nil
}

func (b sessionBox) Open(s string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(s)
	if err != nil || len(data) < b.Overhead() {
		return "", errors.New("invalid sealed mail data")
	}
	plain, err := b.AEAD.Open(nil, nil, data, nil)
	return string(plain), err
}
