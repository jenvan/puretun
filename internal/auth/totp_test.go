package auth

import (
	"testing"
	"time"
)

// RFC 6238 SHA-1 附录 B 向量（取 6 位结果）。
func TestTOTPVectors(t *testing.T) {
	secret := []byte("12345678901234567890")
	vectors := []struct {
		unix int64
		code string
	}{
		{59, "287082"},
		{1111111109, "081804"},
		{1111111111, "050471"},
		{1234567890, "005924"},
		{2000000000, "279037"},
		{20000000000, "353130"},
	}
	for _, v := range vectors {
		now := time.Unix(v.unix, 0)
		if got := TOTPCodeAt(secret, TOTPStep(now)); got != v.code {
			t.Fatalf("t=%d 期望 %s，实际 %s", v.unix, v.code, got)
		}
		step, ok := VerifyTOTP(secret, v.code, now, 1)
		if !ok || step != TOTPStep(now) {
			t.Fatalf("t=%d 校验失败: step=%d ok=%v", v.unix, step, ok)
		}
	}
	if _, ok := VerifyTOTP(secret, "000000", time.Unix(59, 0), 0); ok {
		t.Fatalf("错误验证码不应通过")
	}
	// 允许相邻时间步。
	now := time.Unix(60, 0)
	prev := TOTPCodeAt(secret, TOTPStep(now)-1)
	if _, ok := VerifyTOTP(secret, prev, now, 1); !ok {
		t.Fatalf("相邻步应通过")
	}
}

func TestRecoveryCodesUniqueAndDigest(t *testing.T) {
	codes, hashes, err := GenerateRecoveryCodes(10)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for i, code := range codes {
		if seen[code] || seen[hashes[i]] {
			t.Fatalf("恢复码重复")
		}
		seen[code], seen[hashes[i]] = true, true
		if RecoveryCodeDigest(code) != hashes[i] {
			t.Fatalf("恢复码摘要不一致")
		}
	}
}
