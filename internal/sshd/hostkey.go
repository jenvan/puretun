package sshd

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"os"

	"golang.org/x/crypto/ssh"
)

// LoadOrCreateHostKey 加载 path 处的 host key；不存在则生成 ed25519 私钥并写入（0600）。
func LoadOrCreateHostKey(path string) (ssh.Signer, error) {
	if path == "" {
		return nil, errors.New("sshd: host key path 不能为空")
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if err := generateAndWrite(path); err != nil {
			return nil, err
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("sshd: 读取 host key 失败: %w", err)
	}
	signer, err := ssh.ParsePrivateKey(raw)
	if err != nil {
		return nil, fmt.Errorf("sshd: 解析 host key 失败: %w", err)
	}
	return signer, nil
}

func generateAndWrite(path string) error {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fmt.Errorf("sshd: 生成 ed25519 失败: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		return fmt.Errorf("sshd: 序列化 host key 失败: %w", err)
	}
	pemBytes := pem.EncodeToMemory(block)
	if err := os.WriteFile(path, pemBytes, 0o600); err != nil {
		return fmt.Errorf("sshd: 写入 host key 失败: %w", err)
	}
	return nil
}
