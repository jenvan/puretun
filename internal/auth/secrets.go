package auth

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
)

const KeyVersion = 1

// Sealer 使用随机 nonce 和按用途派生的密钥保存凭据。
type Sealer struct{ aead cipher.AEAD }

func NewSealer(secret string) (*Sealer, error) {
	raw, err := base64.StdEncoding.Strict().DecodeString(secret)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("APP_SECRET_KEY 必须是 32 个随机字节的标准 Base64 编码")
	}
	defer clear(raw)
	key, err := hkdf.Key(sha256.New, raw, nil, "puretun/storage/aes-gcm/v1", 32)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	cipherBlock, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCMWithRandomNonce(cipherBlock)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead}, nil
}

func (s *Sealer) Seal(purpose string, data []byte) []byte {
	return s.aead.Seal(nil, nil, data, []byte(purpose))
}
func (s *Sealer) Open(purpose string, value []byte, version int) ([]byte, error) {
	if version != KeyVersion {
		return nil, errors.New("不支持的加密密钥版本")
	}
	p, err := s.aead.Open(nil, nil, value, []byte(purpose))
	if err != nil {
		return nil, errors.New("凭据校验失败，请检查 APP_SECRET_KEY 与数据库")
	}
	return p, nil
}

func GenerateKey() string {
	key := make([]byte, 32)
	rand.Read(key)
	defer clear(key)
	return base64.StdEncoding.EncodeToString(key)
}
