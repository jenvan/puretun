package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"gopkg.in/yaml.v3"
)

// loader 串行化原子写，避免多 CLI 并发改文件造成 tmp 互相覆盖。
var loader sync.Mutex

// Load 从指定路径读取 YAML 并应用 override，最终走完 ApplyDefaults → override → Validate。
// path 为空或文件不存在时使用纯默认值 + override。
func Load(path string, override Override) (*Config, error) {
	cfg := &Config{}
	if path != "" {
		raw, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("config: 读取 %s 失败: %w", path, err)
		}
		if err == nil {
			if err := yaml.Unmarshal(raw, cfg); err != nil {
				return nil, fmt.Errorf("config: 解析 %s 失败: %w", path, err)
			}
		}
	}
	cfg.ApplyDefaults()
	override.Apply(cfg)
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// Save 把 cfg 原子写入 path：tmp + rename + 进程内 mutex。
func Save(path string, cfg *Config) error {
	if path == "" {
		return errors.New("config: save path 不能为空")
	}
	loader.Lock()
	defer loader.Unlock()

	raw, err := yaml.Marshal(cfg)
	if err != nil {
		return fmt.Errorf("config: 序列化失败: %w", err)
	}
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".puretun-*.tmp")
	if err != nil {
		return fmt.Errorf("config: 创建 tmp 文件失败: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		// 失败路径上清理 tmp
		_ = os.Remove(tmpPath)
	}()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("config: 写入 tmp 失败: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("config: fsync 失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("config: 关闭 tmp 失败: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return fmt.Errorf("config: rename 失败: %w", err)
	}
	return nil
}
