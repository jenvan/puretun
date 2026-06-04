package sshd

import (
	"io"
	"os"
)

// osCreate 在 0600 模式下创建文件；用独立小函数避免在测试 helper 中再 import os。
func osCreate(path string) (io.WriteCloser, error) {
	return os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o600)
}
