package subdomain

import (
	"strings"
	"testing"
)

func TestGenerateLengthRange(t *testing.T) {
	for i := 0; i < 30; i++ {
		s, err := Generate(6, 8, nil)
		if err != nil {
			t.Fatalf("generate: %v", err)
		}
		if len(s) < 6 || len(s) > 8 {
			t.Fatalf("长度越界: %s", s)
		}
		for _, ch := range s {
			if !strings.ContainsRune(alphabet, ch) {
				t.Fatalf("字符集越界: %s", s)
			}
		}
	}
}

func TestGenerateAvoidsAmbiguous(t *testing.T) {
	for i := 0; i < 200; i++ {
		s, err := Generate(8, 8, nil)
		if err != nil {
			t.Fatalf("generate: %v", err)
		}
		for _, bad := range []string{"0", "o", "O", "1", "l", "I"} {
			if strings.Contains(s, bad) {
				t.Fatalf("含歧义字符 %s: %s", bad, s)
			}
		}
	}
}

func TestGenerateRetriesOnCollision(t *testing.T) {
	calls := 0
	_, err := Generate(6, 6, func(string) bool {
		calls++
		return calls < 3 // 前 2 次声称碰撞，第 3 次放行
	})
	if err != nil {
		t.Fatalf("应在重试内成功: %v", err)
	}
	if calls != 3 {
		t.Fatalf("预期 3 次调用，实际 %d", calls)
	}
}

func TestGenerateExhaustion(t *testing.T) {
	_, err := Generate(6, 6, func(string) bool { return true })
	if err != ErrExhausted {
		t.Fatalf("预期 ErrExhausted，实际 %v", err)
	}
}

func TestGenerateRejectsBadLengths(t *testing.T) {
	if _, err := Generate(0, 5, nil); err == nil {
		t.Fatalf("min<=0 应失败")
	}
	if _, err := Generate(8, 4, nil); err == nil {
		t.Fatalf("max<min 应失败")
	}
}
