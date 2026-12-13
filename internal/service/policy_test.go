package service

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/jenvan/puretun/internal/model"
)

func TestHTTPPermissionAndSubdomainPrefix(t *testing.T) {
	_, base, svc := setup(t)
	ctx := t.Context()
	root := base.Config.Domain.Root
	_ = root
	if err := svc.CreateUser(ctx, model.User{Username: "alice"}, "alice-password-123", false); err != nil {
		t.Fatal(err)
	}
	user, _ := svc.store.User(ctx, "alice")
	no := false
	user.AllowHTTP = &no
	if err := svc.EditUser(ctx, "alice", func(u *model.User) error { u.AllowHTTP = &no; return nil }, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CreateMapping(ctx, MappingInput{Username: "alice", Name: "web", Protocol: model.ProtocolHTTP, TargetHost: "localhost", TargetPort: 80}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("未拒绝无 HTTP 权限的映射: %v", err)
	}
	yes := true
	if err := svc.EditUser(ctx, "alice", func(u *model.User) error {
		u.AllowHTTP = &yes
		u.SubdomainPrefix = "alice"
		return nil
	}, nil); err != nil {
		t.Fatal(err)
	}
	m1, err := svc.CreateMapping(ctx, MappingInput{Username: "alice", Name: "web1", Protocol: model.ProtocolHTTP, TargetHost: "localhost", TargetPort: 80})
	if err != nil {
		t.Fatal(err)
	}
	if m1.Subdomain != "alice" {
		t.Fatalf("首个自动子域应使用前缀: %q", m1.Subdomain)
	}
	m2, err := svc.CreateMapping(ctx, MappingInput{Username: "alice", Name: "web2", Protocol: model.ProtocolHTTP, TargetHost: "localhost", TargetPort: 80})
	if err != nil {
		t.Fatal(err)
	}
	if len(m2.Subdomain) <= len("alice-") || m2.Subdomain[:6] != "alice-" {
		t.Fatalf("第二个自动子域应带前缀: %q", m2.Subdomain)
	}
	if _, err := svc.CreateMapping(ctx, MappingInput{Username: "alice", Name: "bad", Protocol: model.ProtocolHTTP, TargetHost: "localhost", TargetPort: 80, Subdomain: "other"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("未拒绝前缀外的子域: %v", err)
	}
	if _, err := svc.CreateMapping(ctx, MappingInput{Username: "alice", Name: "ok", Protocol: model.ProtocolHTTP, TargetHost: "localhost", TargetPort: 80, Subdomain: "alice-ok"}); err != nil {
		t.Fatalf("前缀子域应允许: %v", err)
	}

	if err := svc.CreateUser(ctx, model.User{Username: "bob", SubdomainPrefix: "alice"}, "bob-password-123", false); err == nil {
		t.Fatalf("重复前缀应拒绝")
	}
}

func TestUploadCertificateAndDelete(t *testing.T) {
	_, base, svc := setup(t)
	ctx := t.Context()
	root := base.Config.Domain.Root
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: root},
		DNSNames:  []string{root, "*." + root},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	meta, err := svc.UploadCertificate(ctx, "root", certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Name != "root" || meta.NotAfter.IsZero() {
		t.Fatalf("上传结果异常: %+v", meta)
	}
	list, err := svc.Certificates(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("证书列表异常: %v %d", err, len(list))
	}
	loaded, err := svc.UploadedCertificates(ctx)
	if err != nil || len(loaded) != 1 {
		t.Fatalf("证书解密加载异常: %v %d", err, len(loaded))
	}
	if err := svc.DeleteCertificate(ctx, meta.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ = svc.Certificates(ctx); len(list) != 0 {
		t.Fatalf("删除后仍有证书")
	}
}

func TestRevokeHTTPPermissionDisablesMappings(t *testing.T) {
	_, _, svc := setup(t)
	ctx := t.Context()
	if err := svc.CreateUser(ctx, model.User{Username: "carol"}, "carol-password-123", false); err != nil {
		t.Fatal(err)
	}
	m, err := svc.CreateMapping(ctx, MappingInput{Username: "carol", Name: "web", Protocol: model.ProtocolHTTP, TargetHost: "localhost", TargetPort: 80})
	if err != nil {
		t.Fatal(err)
	}
	no := false
	if err := svc.EditUser(ctx, "carol", func(u *model.User) error { u.AllowHTTP = &no; return nil }, nil); err != nil {
		t.Fatal(err)
	}
	got, err := svc.Mapping(ctx, m.ID, "carol")
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled {
		t.Fatalf("收回 HTTP 权限后映射应停用")
	}
}

func TestNonTCPMappingRejectsPublicPort(t *testing.T) {
	_, _, svc := setup(t)
	ctx := t.Context()
	if err := svc.CreateUser(ctx, model.User{Username: "dave"}, "dave-password-123", false); err != nil {
		t.Fatal(err)
	}
	for _, protocol := range []string{model.ProtocolSSH, model.ProtocolVNC, model.ProtocolRDP} {
		if _, err := svc.CreateMapping(ctx, MappingInput{
			Username: "dave", Name: "bad-" + protocol, Protocol: protocol,
			TargetHost: "localhost", TargetPort: 22, TCPMode: model.TCPModeAuto,
		}); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s 不应允许公网 TCP: %v", protocol, err)
		}
	}
}
