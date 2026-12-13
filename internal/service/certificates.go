package service

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jenvan/puretun/internal/model"
)

const tlsCertKeyPurpose = "tls-cert"

// UploadCertificate 校验并保存后台上传的证书；同名证书会原子替换。
func (s *Service) UploadCertificate(ctx context.Context, name string, certPEM, keyPEM []byte) (model.TLSCertificate, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 64 {
		return model.TLSCertificate{}, fmt.Errorf("%w: 证书名称不能为空且不超过 64 字节", ErrInvalid)
	}
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return model.TLSCertificate{}, fmt.Errorf("%w: 证书或私钥格式无效: %v", ErrInvalid, err)
	}
	if len(pair.Certificate) == 0 {
		return model.TLSCertificate{}, fmt.Errorf("%w: 证书链为空", ErrInvalid)
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return model.TLSCertificate{}, fmt.Errorf("%w: 解析证书失败: %v", ErrInvalid, err)
	}
	now := time.Now()
	if now.After(leaf.NotAfter) {
		return model.TLSCertificate{}, fmt.Errorf("%w: 证书已过期", ErrInvalid)
	}
	if leaf.NotBefore.After(now.Add(24 * time.Hour)) {
		return model.TLSCertificate{}, fmt.Errorf("%w: 证书尚未生效", ErrInvalid)
	}
	cfg, _ := s.SettingsCached()
	if root := strings.TrimSpace(cfg.Domain.Root); root != "" && leaf.VerifyHostname(root) != nil {
		return model.TLSCertificate{}, fmt.Errorf("%w: 证书 SAN 不包含根域名 %s", ErrInvalid, root)
	}
	c := model.TLSCertificate{
		ID: uuid.NewString(), Name: name, CertPEM: append([]byte(nil), certPEM...),
		KeyVersion: 1, NotAfter: leaf.NotAfter.UTC(), CreatedAt: now.UTC(),
	}
	c.KeyCipher = s.sealer.Seal(tlsCertKeyPurpose+":"+c.ID+":v1", keyPEM)
	if old, err := s.store.TLSCertificateByName(ctx, name); err == nil {
		c.ID = old.ID
		c.CreatedAt = old.CreatedAt
		c.KeyCipher = s.sealer.Seal(tlsCertKeyPurpose+":"+c.ID+":v1", keyPEM)
		if err := s.store.UpdateTLSCertificate(ctx, c); err != nil {
			return c, err
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return c, err
	} else if err := s.store.CreateTLSCertificate(ctx, c); err != nil {
		return c, err
	}
	return c, nil
}

// Certificates 返回后台上传的证书元信息。
func (s *Service) Certificates(ctx context.Context) ([]model.TLSCertificate, error) {
	return s.store.TLSCertificates(ctx)
}

// UploadedCertificates 解密并加载后台上传证书，供 CertManager 热加载。
func (s *Service) UploadedCertificates(ctx context.Context) ([]tls.Certificate, error) {
	list, err := s.store.TLSCertificates(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]tls.Certificate, 0, len(list))
	for _, c := range list {
		key, err := s.sealer.Open(tlsCertKeyPurpose+":"+c.ID+":v1", c.KeyCipher, c.KeyVersion)
		if err != nil {
			return nil, fmt.Errorf("解密证书 %s 私钥失败: %w", c.Name, err)
		}
		pair, err := tls.X509KeyPair(c.CertPEM, key)
		clear(key)
		if err != nil {
			return nil, fmt.Errorf("加载证书 %s 失败: %w", c.Name, err)
		}
		if len(pair.Certificate) > 0 && pair.Leaf == nil {
			pair.Leaf, _ = x509.ParseCertificate(pair.Certificate[0])
		}
		out = append(out, pair)
	}
	return out, nil
}

// DeleteCertificate 删除后台上传证书。
func (s *Service) DeleteCertificate(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return ErrInvalid
	}
	return s.store.DeleteTLSCertificate(ctx, id)
}
