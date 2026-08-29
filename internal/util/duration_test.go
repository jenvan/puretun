package util

import "testing"

func TestParseDuration(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"30d", "720h0m0s", false},
		{"30D", "720h0m0s", false},
		{"1d", "24h0m0s", false},
		{"2 d", "48h0m0s", false},
		{"720h", "720h0m0s", false},
		{"1h30m", "1h30m0s", false},
		{"0", "0s", false},
		{"", "0s", false},
		{"abc", "", true},
	}
	for _, tc := range cases {
		got, err := ParseDuration(tc.in)
		if tc.wantErr {
			if err == nil {
				t.Errorf("ParseDuration(%q) 期望失败，实际 OK", tc.in)
			}
			continue
		}
		if err != nil {
			t.Errorf("ParseDuration(%q) 意外失败: %v", tc.in, err)
			continue
		}
		if got.String() != tc.want {
			t.Errorf("ParseDuration(%q) = %q，期望 %q", tc.in, got.String(), tc.want)
		}
	}
}
