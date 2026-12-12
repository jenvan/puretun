package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"

	"golang.org/x/crypto/argon2"
)

const parameters = "$argon2id$v=19$m=19456,t=2,p=1$"

func HashPassword(password string) (string, error) {
	if len(password) < 12 || len(password) > 1024 {
		return "", errors.New("密码须为 12–1024 字节")
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	key := argon2.IDKey([]byte(password), salt, 2, 19456, 1, 32)
	defer clear(key)
	return parameters + base64.RawStdEncoding.EncodeToString(salt) + "$" + base64.RawStdEncoding.EncodeToString(key), nil
}

func VerifyPassword(hash, password string) bool {
	if len(password) < 12 || len(password) > 1024 || !strings.HasPrefix(hash, parameters) {
		return false
	}
	a, b, ok := strings.Cut(strings.TrimPrefix(hash, parameters), "$")
	if !ok || len(a) != 22 || len(b) != 43 {
		return false
	}
	salt, e1 := base64.RawStdEncoding.Strict().DecodeString(a)
	want, e2 := base64.RawStdEncoding.Strict().DecodeString(b)
	if e1 != nil || e2 != nil {
		return false
	}
	key := argon2.IDKey([]byte(password), salt, 2, 19456, 1, 32)
	defer clear(key)
	return subtle.ConstantTimeCompare(key, want) == 1
}
