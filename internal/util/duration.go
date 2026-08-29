// Package util 提供纯工具函数。
package util

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// parseDuration 支持 Go 标准 duration 格式；兜底 "d"/"D"（天）→ "h"，
// 兼容 Go 1.25+ 收紧 ParseDuration 后不再识别 "d" 单位的行为。
// 例："30d" → 720h0m0s。
var dayRegex = regexp.MustCompile(`(?i)(\d+)\s*d\b`)

// ParseDuration 对 duration 字符串做 "d" → "h" 的兼容转换后调用 time.ParseDuration。
func ParseDuration(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "0" {
		return 0, nil
	}
	s = dayRegex.ReplaceAllStringFunc(s, func(m string) string {
		sub := dayRegex.FindStringSubmatch(m)
		days, err := strconv.Atoi(sub[1])
		if err != nil {
			return m
		}
		return strconv.Itoa(days*24) + "h"
	})
	return time.ParseDuration(s)
}
