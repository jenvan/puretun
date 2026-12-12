package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// .env 支持 KEY=VALUE、注释、单引号及 Go 风格双引号；不展开变量或命令。
func readDotEnv(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取 .env: %w", err)
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		invalid := !ok || key == ""
		for i, c := range key {
			if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || i > 0 && c >= '0' && c <= '9') {
				invalid = true
			}
		}
		if strings.HasPrefix(val, "'") {
			if len(val) < 2 || val[len(val)-1] != '\'' {
				invalid = true
			} else {
				val = val[1 : len(val)-1]
			}
		} else if strings.HasPrefix(val, "\"") {
			var e error
			val, e = strconv.Unquote(val)
			invalid = invalid || e != nil
		}
		if _, exists := out[key]; exists {
			invalid = true
		}
		if invalid {
			return nil, fmt.Errorf(".env 第 %d 行格式错误或键重复", n)
		}
		out[key] = val
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("读取 .env: %w", err)
	}
	return out, nil
}
