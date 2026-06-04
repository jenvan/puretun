// Package subdomain 提供随机子域生成器：6-8 位无歧义字符串（去掉 0/o/O/1/l/I），
// 调用方负责传入「该候选是否被占用」的判定函数，发生碰撞最多重试 5 次。
package subdomain

import (
	"crypto/rand"
	"errors"
)

// alphabet 仅包含小写字母+数字，去掉易混淆字符：0/o/1/l。
const alphabet = "23456789abcdefghijkmnpqrstuvwxyz"

// MaxRetry 为发生候选碰撞时的最大重试次数。
const MaxRetry = 5

// ErrExhausted 表示重试用尽仍然无法分配。
var ErrExhausted = errors.New("subdomain: 候选耗尽")

// Generate 返回一个长度 [minLen, maxLen] 的随机子域。
// inUse 由调用方提供，用于检测候选是否已被占用；返回 true 表示已占用，触发重试。
func Generate(minLen, maxLen int, inUse func(string) bool) (string, error) {
	if minLen <= 0 || maxLen < minLen {
		return "", errors.New("subdomain: 长度参数非法")
	}
	for i := 0; i < MaxRetry; i++ {
		length, err := pickLength(minLen, maxLen)
		if err != nil {
			return "", err
		}
		s, err := randomString(length)
		if err != nil {
			return "", err
		}
		if inUse != nil && inUse(s) {
			continue
		}
		return s, nil
	}
	return "", ErrExhausted
}

func pickLength(minLen, maxLen int) (int, error) {
	if minLen == maxLen {
		return minLen, nil
	}
	span := uint32(maxLen - minLen + 1)
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, err
	}
	n := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	return minLen + int(n%span), nil
}

func randomString(n int) (string, error) {
	out := make([]byte, n)
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	for i := 0; i < n; i++ {
		out[i] = alphabet[int(buf[i])%len(alphabet)]
	}
	return string(out), nil
}
