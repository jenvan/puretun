package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// TOTP 参数：RFC 6238 默认 30 秒步长、6 位数字、HMAC-SHA1。
const (
	TOTPStepSeconds = 30
	TOTPDigits      = 6
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret 生成 20 字节随机种子，返回原始字节与 base32（无填充）编码。
func NewTOTPSecret() ([]byte, string, error) {
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		return nil, "", err
	}
	return raw, b32.EncodeToString(raw), nil
}

// TOTPStep 返回某一时刻所属的时间步。
func TOTPStep(t time.Time) int64 { return t.Unix() / TOTPStepSeconds }

// TOTPCodeAt 计算指定时间步的验证码。
func TOTPCodeAt(secret []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac := hmac.New(sha1.New, secret)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := binary.BigEndian.Uint32(sum[offset:offset+4]) & 0x7fffffff
	return fmt.Sprintf("%0*d", TOTPDigits, value%1_000_000)
}

// VerifyTOTP 校验验证码；接受当前步及前后 window 个步长的偏移，返回命中的时间步。
func VerifyTOTP(secret []byte, code string, now time.Time, window int) (int64, bool) {
	code = strings.TrimSpace(code)
	if len(code) != TOTPDigits {
		return 0, false
	}
	current := TOTPStep(now)
	for delta := -window; delta <= window; delta++ {
		step := current + int64(delta)
		if step < 0 {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(TOTPCodeAt(secret, step)), []byte(code)) == 1 {
			return step, true
		}
	}
	return 0, false
}

// TOTPURL 生成供验证器扫描的 otpauth URI。
func TOTPURL(issuer, account, secretB32 string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{}
	q.Set("secret", secretB32)
	q.Set("issuer", issuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", fmt.Sprint(TOTPDigits))
	q.Set("period", fmt.Sprint(TOTPStepSeconds))
	return "otpauth://totp/" + label + "?" + q.Encode()
}
