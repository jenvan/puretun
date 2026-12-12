package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
)

// NewToken 生成高熵 URL 安全 token 及其 SHA-256 摘要（hex）。
func NewToken() (string, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	return token, TokenDigest(token), nil
}

// TokenDigest 返回 token 的 SHA-256 hex 摘要；数据库只保存摘要。
func TokenDigest(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// GenerateRecoveryCodes 生成 n 个一次性恢复码及其摘要；恢复码只显示一次。
func GenerateRecoveryCodes(n int) ([]string, []string, error) {
	if n <= 0 {
		return nil, nil, fmt.Errorf("恢复码数量必须大于零")
	}
	codes := make([]string, n)
	hashes := make([]string, n)
	for i := range codes {
		raw := make([]byte, 10)
		if _, err := rand.Read(raw); err != nil {
			return nil, nil, err
		}
		enc := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
		code := strings.ToLower(enc[0:5] + "-" + enc[5:10] + "-" + enc[10:16])
		codes[i] = code
		hashes[i] = TokenDigest(strings.ReplaceAll(code, "-", ""))
	}
	return codes, hashes, nil
}

// RecoveryCodeDigest 归一化用户输入的恢复码并生成摘要。
func RecoveryCodeDigest(code string) string {
	return TokenDigest(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(code)), "-", ""))
}
