package service

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jenvan/puretun/internal/model"
	"golang.org/x/crypto/ssh"
)

const maxMappingKeys = 32

// MappingKeys 列出映射的访问公钥；仅映射所有者可查询。
func (s *Service) MappingKeys(ctx context.Context, mappingID, username string) ([]model.MappingKey, error) {
	m, err := s.Mapping(ctx, mappingID, username)
	if err != nil {
		return nil, err
	}
	if m.Protocol != model.ProtocolTCP {
		return nil, fmt.Errorf("%w: 访问密钥仅适用于 TCP 映射", ErrInvalid)
	}
	return s.store.MappingKeys(ctx, mappingID)
}

// AddMappingKey 为 TCP 映射登记一把只能通过 SSH 本地转发访问该映射的访问公钥。
func (s *Service) AddMappingKey(ctx context.Context, mappingID, username, name string, authorizedKey []byte) (model.MappingKey, error) {
	m, err := s.Mapping(ctx, mappingID, username)
	if err != nil {
		return model.MappingKey{}, err
	}
	if m.Protocol != model.ProtocolTCP {
		return model.MappingKey{}, fmt.Errorf("%w: 访问密钥仅适用于 TCP 映射", ErrInvalid)
	}
	name = strings.TrimSpace(name)
	if !validName(name) || utf8.RuneCountInString(name) > 64 {
		return model.MappingKey{}, fmt.Errorf("%w: 密钥名称不合法", ErrInvalid)
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey(bytes.TrimSpace(authorizedKey))
	if err != nil {
		return model.MappingKey{}, fmt.Errorf("%w: 公钥格式无效", ErrInvalid)
	}
	fingerprint := ssh.FingerprintSHA256(pub)
	used, err := s.store.KeyFingerprintInUse(ctx, fingerprint)
	if err != nil {
		return model.MappingKey{}, err
	}
	if used {
		return model.MappingKey{}, fmt.Errorf("%w: 该公钥已被账号或其他映射使用", ErrInvalid)
	}
	keys, err := s.store.MappingKeys(ctx, mappingID)
	if err != nil {
		return model.MappingKey{}, err
	}
	if len(keys) >= maxMappingKeys {
		return model.MappingKey{}, fmt.Errorf("%w: 每个映射最多保存 %d 把访问公钥", ErrQuota, maxMappingKeys)
	}
	key := model.MappingKey{
		MappingID:   mappingID,
		Name:        name,
		Algorithm:   pub.Type(),
		PublicKey:   strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))),
		Fingerprint: fingerprint,
		Enabled:     true,
		CreatedAt:   time.Now().UTC(),
	}
	if err = s.store.AddMappingKey(ctx, key); err != nil {
		return model.MappingKey{}, fmt.Errorf("%w: 同名访问公钥或指纹已存在", ErrInvalid)
	}
	// 回读 ID 与时间，确保返回给前端的数据可操作。
	stored, err := s.store.MappingKeys(ctx, mappingID)
	if err != nil {
		return model.MappingKey{}, err
	}
	for _, k := range stored {
		if k.Fingerprint == fingerprint {
			return k, nil
		}
	}
	return key, nil
}

// DeleteMappingKey 撤销映射访问公钥；只能由映射所有者操作。
func (s *Service) DeleteMappingKey(ctx context.Context, mappingID, username string, keyID int64) error {
	if keyID <= 0 {
		return fmt.Errorf("%w: 访问公钥 ID 不合法", ErrInvalid)
	}
	if _, err := s.Mapping(ctx, mappingID, username); err != nil {
		return err
	}
	err := s.store.DeleteMappingKey(ctx, mappingID, keyID)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: 访问公钥不存在", ErrInvalid)
	}
	return err
}

// AuthenticateMappingKey 校验映射访问公钥；只有属于该用户名映射的启用公钥才有效。
func (s *Service) AuthenticateMappingKey(ctx context.Context, username, fingerprint string) *model.Mapping {
	if !accountName.MatchString(username) || s.ActiveUser(ctx, username) == nil {
		return nil
	}
	m, err := s.store.MappingKeyByFingerprint(ctx, fingerprint)
	if err != nil || m.Username != username || !m.Enabled {
		return nil
	}
	return &m
}
