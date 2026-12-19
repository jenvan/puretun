// Package service 在 CLI、SSH 与 Web 路由间共享业务规则。
package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jenvan/puretun/internal/auth"
	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/database"
	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/repository"
	"github.com/jenvan/puretun/internal/session"
	"golang.org/x/crypto/ssh"
)

var (
	ErrInvalid            = errors.New("输入无效")
	ErrForbidden          = errors.New("无权限")
	ErrQuota              = errors.New("配额已用尽")
	ErrMappingOnline      = errors.New("映射已有在线绑定")
	ErrInvalidCredentials = errors.New("用户名或密码错误")
	ErrUnauthorized       = errors.New("未认证或会话已失效")
	ErrReauthRequired     = errors.New("需要重新验证身份")
	ErrSetupClosed        = errors.New("已完成初始化，不能再次初始化")
	ErrSetupTokenInvalid  = errors.New("初始化令牌无效或已过期")
	ErrTOTPRequired       = errors.New("需要完成两步验证")
	ErrTOTPInvalid        = errors.New("验证码无效或已使用")
	ErrTOTPEnabled        = errors.New("已启用两步验证，请先关闭再重新绑定")
	ErrTOTPNotEnabled     = errors.New("尚未启用两步验证")
	ErrGatewayCodeInvalid = errors.New("授权码无效、已使用或已过期")
)

var cryptoRandRead = rand.Read

var accountName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,63}$`)
var subdomain = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// reservedSubdomains 是根域服务保留的第一级标签，映射不可占用。
var reservedSubdomains = map[string]bool{
	"www": true, "admin": true, "api": true, "ws": true, "webhooks": true, "health": true,
	"ssh": true, "vnc": true, "rdp": true, "assets": true, "static": true, "mail": true,
	"root": true, "panel": true, "puretun": true, "tunnel": true,
}

const keyPurpose = "install-key:v1"

var keyProbe = []byte("puretun-installation-key")

// Runtime 是 service 对在线运行时的最小依赖，由 session.Registry 实现。
type Runtime interface {
	CloseUserConnections(username string) int
	SetMappingEnabled(mappingID string, enabled bool) bool
	TerminateMapping(mappingID string) bool
	UpdateMappingSubdomain(mappingID, sub string) bool
	AdoptMapping(bindingID string, m model.Mapping) error
	BindingView(id string) (session.BindingView, bool)
	MappingOnline(mappingID string) bool
	SetMappingAnonymous(mappingID string, anonymous bool) bool
	BindingStats(mappingID string) (online bool, bytesIn, bytesOut int64)
	MappingBinding(mappingID string) (session.BindingView, bool)
	BindingsSnapshot() []session.TrafficBinding
	OpenMappingChannel(mappingID string) (net.Conn, error)
}

// VerifyKey 不写入数据库，供离线恢复核对。
func VerifyKey(ctx context.Context, db *sql.DB, sealer *auth.Sealer) error {
	var cipher []byte
	if err := db.QueryRowContext(ctx, "SELECT verifier FROM install_key WHERE id=1").Scan(&cipher); err != nil {
		return err
	}
	got, err := sealer.Open(keyPurpose, cipher, auth.KeyVersion)
	if err != nil {
		return err
	}
	defer clear(got)
	if !bytes.Equal(got, keyProbe) {
		return errors.New("数据库密钥校验记录无效")
	}
	return nil
}

type Service struct {
	store         repository.Store
	base          config.Layer
	current       config.Layer
	sealer        *auth.Sealer
	runtime       Runtime
	mu            sync.Mutex
	started       bool
	passwordSlots chan struct{}
	dummyHash     string
}

func New(ctx context.Context, db *sql.DB, base config.Layer) (*Service, error) {
	sealer, err := auth.NewSealer(base.Config.AppSecretKey)
	if err != nil {
		return nil, err
	}
	_, err = db.ExecContext(ctx, "INSERT INTO install_key(id,verifier) VALUES(1,?) ON CONFLICT(id) DO NOTHING", sealer.Seal(keyPurpose, keyProbe))
	if err != nil {
		return nil, err
	}
	if err = VerifyKey(ctx, db, sealer); err != nil {
		return nil, err
	}
	dummy, err := auth.HashPassword("puretun-dummy-password-for-timing")
	if err != nil {
		return nil, err
	}
	return &Service{store: repository.Store{DB: db}, base: base, sealer: sealer, passwordSlots: make(chan struct{}, 4), dummyHash: dummy}, nil
}

// SetRuntime 注入在线运行时；须在 Start 前调用。
func (s *Service) SetRuntime(r Runtime) { s.runtime = r }

func (s *Service) compose(records map[string]repository.Setting) (config.Layer, error) {
	decoded := make(map[string][]byte, len(records))
	defer func() {
		for k, b := range decoded {
			if f, _ := config.Lookup(k); f.Secret && records[k].KeyVersion != 0 {
				clear(b)
			}
		}
	}()
	for k, v := range records {
		f, ok := config.Lookup(k)
		if !ok || !f.Managed {
			return config.Layer{}, fmt.Errorf("数据库中的设置 %q 不支持覆盖", k)
		}
		if f.Secret {
			raw, err := s.sealer.Open("setting:"+k+":v1", v.Data, v.KeyVersion)
			if err != nil {
				return config.Layer{}, fmt.Errorf("设置 %s: %w", k, err)
			}
			decoded[k] = raw
		} else {
			if v.KeyVersion != 0 {
				return config.Layer{}, fmt.Errorf("设置 %s 的加密标识出错", k)
			}
			decoded[k] = v.Data
		}
	}
	return s.base.WithOverrides(decoded)
}

// Start 按持久化期望状态启动运行时；失败保持可修正的版本，不冒充已生效。
func (s *Service) Start(ctx context.Context, apply func(config.Config) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	settings, st, err := s.store.Settings(ctx)
	if err != nil {
		return err
	}
	desired, err := s.compose(settings)
	if err == nil {
		err = apply(desired.Config)
	}
	if err != nil {
		return errors.Join(err, s.store.Finish(context.WithoutCancel(ctx), st.Revision, false))
	}
	if err = s.store.Finish(ctx, st.Revision, true); err != nil {
		return err
	}
	s.current = desired
	s.started = true
	return nil
}

type SettingsView struct {
	repository.State
	Effective map[string]config.Value `json:"effective"`
	Desired   map[string]config.Value `json:"desired"`
}

func (s *Service) Settings(ctx context.Context) (SettingsView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings(ctx)
}
func (s *Service) settings(ctx context.Context) (SettingsView, error) {
	m, st, err := s.store.Settings(ctx)
	if err != nil {
		return SettingsView{}, err
	}
	desired, err := s.compose(m)
	if err != nil {
		return SettingsView{}, err
	}
	out := SettingsView{State: st, Desired: desired.Describe()}
	if s.started {
		out.Effective = s.current.Describe()
	}
	return out, nil
}

// UpdateSetting 校验完整期望配置后保存。已接通的纯内存策略热生效，其他变更在重启时应用。
func (s *Service) UpdateSetting(ctx context.Context, rev int64, key string, value *string) (SettingsView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, exists := config.Lookup(key)
	if !exists || !f.Managed {
		return SettingsView{}, fmt.Errorf("%w: 字段不可覆盖", ErrInvalid)
	}
	m, st, err := s.store.Settings(ctx)
	if err != nil {
		return SettingsView{}, err
	}
	if rev != st.Revision {
		return SettingsView{}, repository.ErrConflict
	}
	var store *repository.Setting
	if value != nil {
		v := repository.Setting{Data: []byte(*value)}
		if len(v.Data) > 65536 {
			return SettingsView{}, ErrInvalid
		}
		if f.Secret {
			cipher := s.sealer.Seal("setting:"+key+":v1", v.Data)
			clear(v.Data)
			v.Data = cipher
			v.KeyVersion = auth.KeyVersion
		}
		store = &v
		m[key] = v
	} else {
		delete(m, key)
	}
	l, err := s.compose(m)
	if err != nil {
		return SettingsView{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if store != nil && !f.Secret {
		store.Data, err = f.Encode(&l.Config)
		if err != nil {
			return SettingsView{}, err
		}
	}
	applyNow := s.started && st.Status == "applied" && (key == "session.default_duration" || key == "account_defaults.default_expiry" || key == "web.homepage_hosts" || key == "web.unknown_host_status" || key == "web.unknown_host_body")
	if err = s.store.Set(ctx, rev, key, store, applyNow); err != nil {
		return SettingsView{}, err
	}
	if applyNow {
		s.current = l
	}
	return s.settings(ctx)
}

// SettingsCached 返回当前已生效的配置快照（Web 会话有效期等使用）。
func (s *Service) SettingsCached() (config.Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.started {
		return config.Config{}, errors.New("服务尚未完成启动")
	}
	return s.current.Config, nil
}

// HomepageHosts 返回允许显示官网首页并作为根域别名处理的域名列表。
func (s *Service) HomepageHosts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current.Config.HomepageHostsList()
}

// UnknownHostResponse 返回未配置域名/未匹配子域名的 HTTP 状态和响应文本。
func (s *Service) UnknownHostResponse() (int, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current.Config.UnknownHostResponse()
}

// DefaultSessionDuration 返回新连接使用的当前默认时长。
func (s *Service) DefaultSessionDuration() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current.Config.Session.DefaultDuration
}

// MaxConnections 返回用户并发连接配额；用户未设置时继承全局默认。
func (s *Service) MaxConnections(u model.User) int {
	if u.MaxConnections != nil {
		return *u.MaxConnections
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current.Config.AccountDefaults.MaxConnections
}

// MaxMappings 返回用户映射数量配额。
func (s *Service) MaxMappings(u model.User) int {
	if u.MaxMappings != nil {
		return *u.MaxMappings
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current.Config.AccountDefaults.MaxMappings
}

// AllowEgress 返回用户是否允许出站代理（需全局开关同时开启）。
func (s *Service) AllowEgress(u model.User) bool {
	if u.AllowEgress != nil {
		return *u.AllowEgress
	}
	return false
}

// AllowHTTP 返回用户是否允许创建 HTTP 映射；未设置时继承允许。
func (s *Service) AllowHTTP(u model.User) bool {
	if u.AllowHTTP != nil {
		return *u.AllowHTTP
	}
	return true
}

// ValidateSubdomainPrefix 校验用户子域前缀的格式和占用情况。
func (s *Service) ValidateSubdomainPrefix(ctx context.Context, username, prefix string) error {
	prefix = strings.TrimSpace(prefix)
	if prefix == "" {
		return nil
	}
	if !validSubdomain(prefix) {
		return fmt.Errorf("%w: 子域前缀不合法或属于保留名", ErrInvalid)
	}
	var owner string
	err := s.store.DB.QueryRowContext(ctx, "SELECT username FROM users WHERE subdomain_prefix=? AND username<>?", prefix, username).Scan(&owner)
	if err == nil {
		return fmt.Errorf("%w: 子域前缀已被占用", repository.ErrConflict)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	return nil
}

// AllowTCP 返回用户是否允许原生公网 TCP 暴露。
func (s *Service) AllowTCP(u model.User) bool {
	if u.AllowTCP != nil {
		return *u.AllowTCP
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current.Config.AccountDefaults.AllowTCP
}

func (s *Service) Users(ctx context.Context) ([]model.User, error) { return s.store.Users(ctx) }
func (s *Service) ActiveUser(ctx context.Context, name string) *model.User {
	u, err := s.store.User(ctx, name)
	if err != nil || !u.IsEnabled() || u.IsExpired() {
		return nil
	}
	return &u
}
func (s *Service) Authenticate(ctx context.Context, name, password string) *model.User {
	if !accountName.MatchString(name) {
		return nil
	}
	select {
	case s.passwordSlots <- struct{}{}:
		defer func() { <-s.passwordSlots }()
	default:
		return nil
	}
	u := s.ActiveUser(ctx, name)
	if u == nil || !auth.VerifyPassword(u.PasswordHash, password) {
		return nil
	}
	return u
}

// AuthenticateKey 校验用户公钥认证：按 SHA256 指纹匹配已启用且启用的具名公钥。
func (s *Service) AuthenticateKey(ctx context.Context, name, fingerprint string) *model.User {
	if !accountName.MatchString(name) {
		return nil
	}
	u := s.ActiveUser(ctx, name)
	if u == nil {
		return nil
	}
	if _, err := s.store.SSHKeyByFingerprint(ctx, name, fingerprint); err != nil {
		return nil
	}
	return u
}

func validUser(u model.User) error {
	if !accountName.MatchString(u.Username) || len(u.Note) > 2048 || u.Duration < 0 || u.Expiry < 0 {
		return ErrInvalid
	}
	if u.MaxConnections != nil && (*u.MaxConnections < 1 || *u.MaxConnections > 4096) {
		return ErrInvalid
	}
	if u.MaxMappings != nil && (*u.MaxMappings < 1 || *u.MaxMappings > 4096) {
		return ErrInvalid
	}
	for _, port := range u.AllowedPorts {
		if port < 1 || port > 65535 {
			return ErrInvalid
		}
	}
	return nil
}

func (s *Service) CreateUser(ctx context.Context, u model.User, password string, inheritExpiry bool) error {
	u.SubdomainPrefix = strings.TrimSpace(u.SubdomainPrefix)
	if err := validUser(u); err != nil {
		return err
	}
	if err := s.ValidateSubdomainPrefix(ctx, u.Username, u.SubdomainPrefix); err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.store.User(ctx, u.Username); err == nil {
		return fmt.Errorf("%w: 用户名已存在", repository.ErrConflict)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if u.Role == "" {
		u.Role = "user"
	}
	u.PasswordHash = hash
	u.TOTPSecret = nil
	u.TOTPSecretVersion = 0
	u.TOTPEnabled = false
	u.TOTPLastStep = 0
	if u.CreatedAt.IsZero() {
		u.CreatedAt = time.Now().UTC()
	}
	if inheritExpiry {
		u.Expiry = s.current.Config.AccountDefaults.DefaultExpiry
	}
	return s.store.PutUser(ctx, u)
}

func (s *Service) EditUser(ctx context.Context, name string, edit func(*model.User) error, password *string) error {
	var hash string
	if password != nil {
		var err error
		hash, err = auth.HashPassword(*password)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalid, err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	u, err := s.store.User(ctx, name)
	if err != nil {
		return err
	}
	tcpDefault := s.current.Config.AccountDefaults.AllowTCP
	allowTCPEffective := func(user model.User) bool {
		if user.AllowTCP != nil {
			return *user.AllowTCP
		}
		return tcpDefault
	}
	oldAllowHTTP, oldAllowTCP := s.AllowHTTP(u), allowTCPEffective(u)
	if err = edit(&u); err != nil {
		return err
	}
	u.SubdomainPrefix = strings.TrimSpace(u.SubdomainPrefix)
	if err = validUser(u); err != nil {
		return err
	}
	if err = s.ValidateSubdomainPrefix(ctx, name, u.SubdomainPrefix); err != nil {
		return err
	}
	if u.SubdomainPrefix != "" {
		mappings, err := s.store.MappingsByUser(ctx, name)
		if err != nil {
			return err
		}
		for _, m := range mappings {
			if m.Protocol != model.ProtocolHTTP {
				continue
			}
			if m.Subdomain != u.SubdomainPrefix && !strings.HasPrefix(m.Subdomain, u.SubdomainPrefix+"-") {
				return fmt.Errorf("%w: 已有 HTTP 子域 %s 不符合前缀 %s，请先调整映射", ErrForbidden, m.Subdomain, u.SubdomainPrefix)
			}
		}
	}
	if password != nil {
		u.PasswordHash = hash
	}
	if err = s.ensureAdminRemains(ctx, name, u); err != nil {
		return err
	}
	if err = s.store.PutUser(ctx, u); err != nil {
		return err
	}
	if s.runtime != nil && (!u.IsEnabled() || u.IsExpired()) {
		s.runtime.CloseUserConnections(name)
	}
	// 收回 HTTP/TCP 权限时同步停用依赖该权限的映射并终止业务流。
	revokeHTTP := oldAllowHTTP && !s.AllowHTTP(u)
	revokeTCP := oldAllowTCP && !allowTCPEffective(u)
	if revokeHTTP || revokeTCP {
		mappings, err := s.store.MappingsByUser(ctx, name)
		if err != nil {
			return err
		}
		for _, m := range mappings {
			if !m.Enabled {
				continue
			}
			if revokeHTTP && m.Protocol == model.ProtocolHTTP ||
				revokeTCP && (m.Protocol == model.ProtocolTCP || m.TCPMode != model.TCPModeNone) {
				if _, err := s.store.SetMappingEnabled(ctx, m.ID, false); err != nil {
					return err
				}
				if s.runtime != nil {
					s.runtime.SetMappingEnabled(m.ID, false)
					s.runtime.TerminateMapping(m.ID)
				}
			}
		}
	}
	return nil
}

// EditUserAsAdmin 是管理面的用户编辑入口：密码变更、停用或过期后撤销
// 目标用户全部 Web 会话（密码变更同时断开其既有 SSH 连接）。
func (s *Service) EditUserAsAdmin(ctx context.Context, name string, edit func(*model.User) error, password *string) error {
	if err := s.EditUser(ctx, name, edit, password); err != nil {
		return err
	}
	u, err := s.store.User(ctx, name)
	if err != nil {
		return err
	}
	if password != nil && s.runtime != nil {
		s.runtime.CloseUserConnections(name)
	}
	if password != nil || !u.IsEnabled() || u.IsExpired() {
		return s.store.RevokeUserSessions(ctx, name, "")
	}
	return nil
}

// ensureAdminRemains 阻止停用、过期、降级或删除最后一个有效管理员。
func (s *Service) ensureAdminRemains(ctx context.Context, name string, next model.User) error {
	old, err := s.store.User(ctx, name)
	if err != nil {
		return err
	}
	if old.Role != "admin" {
		return nil
	}
	if next.Role == "admin" && next.IsEnabled() && !next.IsExpired() {
		return nil
	}
	admins, err := s.store.CountActiveAdmins(ctx, time.Now().UTC())
	if err != nil {
		return err
	}
	if admins <= 1 {
		return fmt.Errorf("%w: 至少保留一个有效管理员", ErrForbidden)
	}
	return nil
}

// ResetTOTP 由本机 CLI 救援：清除 TOTP 种子与恢复码；既有 Web 会话全部撤销。
func (s *Service) ResetTOTP(ctx context.Context, username string) error {
	if _, err := s.store.User(ctx, username); err != nil {
		return err
	}
	if err := s.store.DisableTOTP(ctx, username); err != nil {
		return err
	}
	if err := s.store.ReplaceRecoveryCodes(ctx, username, nil, time.Now().UTC()); err != nil {
		return err
	}
	return s.store.RevokeUserSessions(ctx, username, "")
}
func (s *Service) DeleteUser(ctx context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	u, err := s.store.User(ctx, name)
	if err != nil {
		return err
	}
	if u.Role == "admin" && u.IsEnabled() && !u.IsExpired() {
		admins, err := s.store.CountActiveAdmins(ctx, time.Now().UTC())
		if err != nil {
			return err
		}
		if admins <= 1 {
			return fmt.Errorf("%w: 至少保留一个有效管理员", ErrForbidden)
		}
	}
	if s.runtime != nil {
		s.runtime.CloseUserConnections(name)
	}
	return s.store.DeleteUser(ctx, name)
}

// AddSSHKey 解析 authorized_keys 行并登记具名公钥。
func (s *Service) AddSSHKey(ctx context.Context, username, name string, authorizedKey []byte) (model.SSHKey, error) {
	if !accountName.MatchString(username) || strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > 64 {
		return model.SSHKey{}, ErrInvalid
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey(bytes.TrimSpace(authorizedKey))
	if err != nil {
		return model.SSHKey{}, fmt.Errorf("%w: 公钥格式无效", ErrInvalid)
	}
	if _, err = s.store.User(ctx, username); err != nil {
		return model.SSHKey{}, err
	}
	if used, err := s.store.MappingKeyFingerprintExists(ctx, ssh.FingerprintSHA256(pub)); err != nil {
		return model.SSHKey{}, err
	} else if used {
		return model.SSHKey{}, fmt.Errorf("%w: 该公钥已用于映射访问，不能再登记为账号公钥", ErrInvalid)
	}
	k := model.SSHKey{
		Username: username, Name: name, Algorithm: pub.Type(),
		PublicKey:   strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))),
		Fingerprint: ssh.FingerprintSHA256(pub),
		Enabled:     true, CreatedAt: time.Now().UTC(),
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err = s.store.AddSSHKey(ctx, k); err != nil {
		return model.SSHKey{}, fmt.Errorf("%w: 同名公钥或指纹已存在", ErrInvalid)
	}
	k.ID, k.CreatedAt = 0, time.Time{}
	if stored, err := s.store.SSHKeys(ctx, username); err == nil {
		for _, item := range stored {
			if item.Fingerprint == k.Fingerprint {
				return item, nil
			}
		}
	}
	return k, nil
}

// SSHKeys 列出用户的具名公钥。
func (s *Service) SSHKeys(ctx context.Context, username string) ([]model.SSHKey, error) {
	return s.store.SSHKeys(ctx, username)
}

// DeleteSSHKey 删除用户的具名公钥。
func (s *Service) DeleteSSHKey(ctx context.Context, username, name string) error {
	return s.store.DeleteSSHKey(ctx, username, name)
}

// MappingInput 是新建映射的输入。
type MappingInput struct {
	Username    string `json:"username"`
	Name        string `json:"name"`
	Group       string `json:"group"`
	Protocol    string `json:"protocol"`
	TargetHost  string `json:"target_host"`
	TargetPort  int    `json:"target_port"`
	Anonymous   bool   `json:"anonymous"`
	Subdomain   string `json:"subdomain"`
	TCPMode     string `json:"tcp_mode"`
	TCPPort     int    `json:"tcp_port"`
	TCPAccess   string `json:"tcp_access"`
	RewriteHost bool   `json:"rewrite_host"`
	Enabled     *bool  `json:"enabled,omitempty"`
}

// MappingPatch 是映射更新输入；nil 表示不修改。
type MappingPatch struct {
	Name        *string `json:"name"`
	Group       *string `json:"group"`
	TargetHost  *string `json:"target_host"`
	TargetPort  *int    `json:"target_port"`
	Protocol    *string `json:"protocol"`
	Anonymous   *bool   `json:"anonymous"`
	Subdomain   *string `json:"subdomain"`
	TCPMode     *string `json:"tcp_mode"`
	TCPPort     *int    `json:"tcp_port"`
	TCPAccess   *string `json:"tcp_access"`
	RewriteHost *bool   `json:"rewrite_host"`
	Enabled     *bool   `json:"enabled"`
}

// MappingUpdate 描述更新对客户端命令的影响。
type MappingUpdate struct {
	Mapping         model.Mapping `json:"mapping"`
	RestartRequired bool          `json:"restart_required"`
	Reason          string        `json:"reason,omitempty"`
}

// MappingView 是映射及其在线状态视图。
type MappingView struct {
	model.Mapping
	Online bool `json:"online"`
}

func validName(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > 64 {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

func validTargetHost(s string) bool {
	if s == "" {
		return true
	}
	if len(s) > 255 {
		return false
	}
	return !strings.ContainsAny(s, " \t\r\n/")
}

func validSubdomain(s string) bool {
	return subdomain.MatchString(s) && !reservedSubdomains[s]
}

// normalizeMapping 校验并把输入规范化为待写入的映射。
func (s *Service) normalizeMapping(ctx context.Context, m model.Mapping, user model.User) (model.Mapping, error) {
	if !validName(m.Name) || !validName(m.Group) && m.Group != "" {
		return m, fmt.Errorf("%w: 名称或分组不合法", ErrInvalid)
	}
	m.Name = strings.TrimSpace(m.Name)
	m.Group = strings.TrimSpace(m.Group)
	if !model.ProtocolKnown(m.Protocol) {
		return m, fmt.Errorf("%w: 未知协议", ErrInvalid)
	}
	if !validTargetHost(m.TargetHost) || m.TargetPort < 0 || m.TargetPort > 65535 {
		return m, fmt.Errorf("%w: 目标地址或端口不合法", ErrInvalid)
	}
	switch m.Protocol {
	case model.ProtocolHTTP:
		if !s.AllowHTTP(user) {
			return m, fmt.Errorf("%w: 用户未获准创建 HTTP 映射", ErrForbidden)
		}
		prefix := strings.TrimSpace(user.SubdomainPrefix)
		if m.Subdomain == "" {
			sub, err := s.uniqueSubdomainForUser(ctx, prefix)
			if err != nil {
				return m, err
			}
			m.Subdomain = sub
		}
		if !validSubdomain(m.Subdomain) {
			return m, fmt.Errorf("%w: 子域不合法或属于保留名", ErrInvalid)
		}
		if m.RewriteHost && (strings.TrimSpace(m.TargetHost) == "" || m.TargetPort <= 0) {
			return m, fmt.Errorf("%w: 启用 Host 改写时需要声明目标主机和端口", ErrInvalid)
		}
		if prefix != "" && m.Subdomain != prefix && !strings.HasPrefix(m.Subdomain, prefix+"-") {
			return m, fmt.Errorf("%w: 子域必须使用前缀 %s 或以 %s- 开头", ErrForbidden, prefix, prefix)
		}
		m.TCPMode, m.TCPPort, m.TCPAccess = model.TCPModeNone, nil, model.TCPAccessDirect
	case model.ProtocolTCP:
		m.Subdomain = ""
		m.RewriteHost = false
		if m.TCPAccess == "" {
			m.TCPAccess = model.TCPAccessDirect
		}
		if m.TCPAccess != model.TCPAccessDirect && m.TCPAccess != model.TCPAccessSSH {
			return m, fmt.Errorf("%w: TCP 访问方式无效", ErrInvalid)
		}
		if !s.AllowTCP(user) {
			return m, fmt.Errorf("%w: 用户未获准公开原生 TCP", ErrForbidden)
		}
		if m.TCPAccess == model.TCPAccessSSH {
			// 保持 tcp_mode 合法值，但不申请公网端口；实际由 SSH 本地转发生效。
			m.TCPMode, m.TCPPort = model.TCPModeAuto, nil
		} else {
			if m.TCPMode == "" {
				m.TCPMode = model.TCPModeAuto
			}
			if m.TCPMode == model.TCPModeNone {
				return m, fmt.Errorf("%w: tcp 映射必须公开 TCP 入口", ErrInvalid)
			}
			if m.TCPMode != model.TCPModeAuto && m.TCPMode != model.TCPModeFixed {
				return m, fmt.Errorf("%w: TCP 公网模式无效", ErrInvalid)
			}
		}
	default:
		m.Subdomain = ""
		m.RewriteHost = false
		if m.TCPMode != "" && m.TCPMode != model.TCPModeNone {
			return m, fmt.Errorf("%w: SSH/VNC/RDP 仅支持 Web 入口；如需公网端口请使用 TCP 类型", ErrInvalid)
		}
		m.TCPMode, m.TCPPort, m.TCPAccess = model.TCPModeNone, nil, model.TCPAccessDirect
	}
	if m.TCPMode == model.TCPModeFixed {
		if m.TCPPort == nil || *m.TCPPort <= 0 || *m.TCPPort > 65535 {
			return m, fmt.Errorf("%w: 固定端口不合法", ErrInvalid)
		}
		if !s.portAllowed(user, *m.TCPPort) {
			return m, fmt.Errorf("%w: 固定端口不在用户允许列表内", ErrForbidden)
		}
		if err := s.checkPortAvailable(*m.TCPPort); err != nil {
			return m, err
		}
	} else {
		m.TCPPort = nil
	}
	if m.Protocol != model.ProtocolHTTP {
		m.Anonymous = false
	}
	return m, nil
}

// portAllowed 报告固定端口是否命中用户允许列表。
func (s *Service) portAllowed(user model.User, port int) bool {
	for _, p := range user.AllowedPorts {
		if p == port {
			return true
		}
	}
	return false
}

// checkPortAvailable 拒绝固定端口占用监听或其他服务端口。
func (s *Service) checkPortAvailable(port int) error {
	s.mu.Lock()
	cfg := s.current.Config
	s.mu.Unlock()
	for _, addr := range []string{cfg.Listen.SSH, cfg.Listen.HTTP, cfg.Listen.HTTPS} {
		if config.ListenPort(addr) == port {
			return fmt.Errorf("%w: 端口 %d 被服务监听占用", ErrInvalid, port)
		}
	}
	if port >= cfg.TCPPool.WebOnlyRange[0] && port <= cfg.TCPPool.WebOnlyRange[1] {
		return fmt.Errorf("%w: 端口 %d 属于 Web-only 逻辑端口区间", ErrInvalid, port)
	}
	return nil
}

func (s *Service) uniqueSubdomainForUser(ctx context.Context, prefix string) (string, error) {
	if prefix == "" {
		return s.uniqueSubdomain(ctx)
	}
	var n int
	if err := s.store.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM mappings WHERE subdomain=?", prefix).Scan(&n); err != nil {
		return "", err
	}
	if n == 0 {
		return prefix, nil
	}
	for attempt := 0; attempt < 32; attempt++ {
		sub := prefix + "-" + randomLabel(s.current.Config.Domain.SubdomainLength)
		if err := s.store.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM mappings WHERE subdomain=?", sub).Scan(&n); err != nil {
			return "", err
		}
		if n == 0 {
			return sub, nil
		}
	}
	return "", errors.New("无法分配唯一子域")
}

func (s *Service) uniqueSubdomain(ctx context.Context) (string, error) {
	for attempt := 0; attempt < 32; attempt++ {
		sub := randomLabel(s.current.Config.Domain.SubdomainLength)
		var n int
		if err := s.store.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM mappings WHERE subdomain=?", sub).Scan(&n); err != nil {
			return "", err
		}
		if n == 0 {
			return sub, nil
		}
	}
	return "", errors.New("无法生成唯一子域")
}

// randomLabel 生成给定长度的无歧义小写标签，用于子域与映射 ID。
func randomLabel(n int) string {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	out := make([]byte, n)
	for i := range out {
		var b [1]byte
		for {
			if _, err := cryptoRandRead(b[:]); err != nil {
				continue
			}
			if int(b[0]) < 256-256%len(alphabet) {
				out[i] = alphabet[int(b[0])%len(alphabet)]
				break
			}
		}
	}
	return string(out)
}

func newMappingID() string { return "mp-" + randomLabel(10) }

// CreateMapping 校验配额与资源后写入持久映射。
func (s *Service) CreateMapping(ctx context.Context, in MappingInput) (model.Mapping, error) {
	if !accountName.MatchString(in.Username) {
		return model.Mapping{}, ErrInvalid
	}
	user, err := s.store.User(ctx, in.Username)
	if err != nil {
		return model.Mapping{}, err
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	now := time.Now().UTC()
	m := model.Mapping{
		ID: newMappingID(), Username: in.Username, Name: in.Name, Group: in.Group,
		Protocol: in.Protocol, TargetHost: in.TargetHost, TargetPort: in.TargetPort,
		Enabled: enabled, Anonymous: in.Anonymous, Subdomain: in.Subdomain,
		TCPMode: in.TCPMode, TCPAccess: in.TCPAccess, RewriteHost: in.RewriteHost, Revision: 1, CreatedAt: now, UpdatedAt: now,
	}
	if in.TCPPort > 0 {
		port := in.TCPPort
		m.TCPPort = &port
	}
	if m, err = s.normalizeMapping(ctx, m, user); err != nil {
		return model.Mapping{}, err
	}
	s.mu.Lock()
	maxMappings := s.maxMappingsLocked(user)
	err = s.store.CreateMapping(ctx, m, maxMappings)
	s.mu.Unlock()
	switch {
	case errors.Is(err, repository.ErrQuota):
		return model.Mapping{}, ErrQuota
	case errors.Is(err, repository.ErrSubdomainTaken):
		return model.Mapping{}, fmt.Errorf("%w: 子域已被占用", ErrInvalid)
	case errors.Is(err, repository.ErrPortTaken):
		return model.Mapping{}, fmt.Errorf("%w: 固定端口已被占用", ErrInvalid)
	}
	if err != nil {
		return model.Mapping{}, err
	}
	return m, nil
}

func (s *Service) maxMappingsLocked(user model.User) int {
	if user.MaxMappings != nil {
		return *user.MaxMappings
	}
	return s.current.Config.AccountDefaults.MaxMappings
}

// Mapping 按 ID 查询；username 非空时校验归属。
func (s *Service) Mapping(ctx context.Context, id, username string) (model.Mapping, error) {
	m, err := s.store.Mapping(ctx, id)
	if err != nil {
		return model.Mapping{}, err
	}
	if username != "" && m.Username != username {
		return model.Mapping{}, ErrForbidden
	}
	return m, nil
}

// Mappings 列出映射；username 为空时列出全部（管理视角）。
func (s *Service) Mappings(ctx context.Context, username string) ([]MappingView, error) {
	var (
		list []model.Mapping
		err  error
	)
	if username == "" {
		list, err = s.store.AllMappings(ctx)
	} else {
		list, err = s.store.MappingsByUser(ctx, username)
	}
	if err != nil {
		return nil, err
	}
	out := make([]MappingView, len(list))
	for i, m := range list {
		out[i] = MappingView{Mapping: m, Online: s.online(m.ID)}
	}
	return out, nil
}

func (s *Service) online(mappingID string) bool {
	if s.runtime == nil {
		return false
	}
	return s.runtime.MappingOnline(mappingID)
}

// UpdateMapping 更新映射：先写数据库，再按差异调整运行时资源。
func (s *Service) UpdateMapping(ctx context.Context, id, username string, patch MappingPatch) (MappingUpdate, error) {
	m, err := s.Mapping(ctx, id, username)
	if err != nil {
		return MappingUpdate{}, err
	}
	original := m
	if err = s.applyMappingPatch(ctx, &m, patch); err != nil {
		return MappingUpdate{}, err
	}
	user, err := s.store.User(ctx, m.Username)
	if err != nil {
		return MappingUpdate{}, err
	}
	normalized, err := s.normalizeMapping(ctx, m, user)
	if err != nil {
		return MappingUpdate{}, err
	}
	normalized.Revision = m.Revision
	normalized.UpdatedAt = time.Now().UTC()
	result := MappingUpdate{Mapping: normalized}
	// 无法热改的差异：协议、公网端口、访问方式、声明目标变化都要求客户端重建命令。
	protocolChanged := original.Protocol != normalized.Protocol
	portChanged := (original.TCPPort == nil) != (normalized.TCPPort == nil) ||
		(original.TCPPort != nil && normalized.TCPPort != nil && *original.TCPPort != *normalized.TCPPort)
	accessChanged := original.TCPAccess != normalized.TCPAccess
	if protocolChanged || portChanged || accessChanged {
		result.RestartRequired = true
		result.Reason = "协议、公网端口或访问方式已变化，请重新执行客户端命令"
	}
	if original.TargetHost != normalized.TargetHost || original.TargetPort != normalized.TargetPort {
		result.RestartRequired = true
		result.Reason = "声明目标已变化，请按新目标重新执行 -R 命令"
	}
	s.mu.Lock()
	err = s.store.UpdateMapping(ctx, normalized, m.Revision)
	s.mu.Unlock()
	switch {
	case errors.Is(err, repository.ErrConflict):
		return MappingUpdate{}, err
	case errors.Is(err, repository.ErrSubdomainTaken):
		return MappingUpdate{}, fmt.Errorf("%w: 子域已被占用", ErrInvalid)
	case errors.Is(err, repository.ErrPortTaken):
		return MappingUpdate{}, fmt.Errorf("%w: 固定端口已被占用", ErrInvalid)
	case err != nil:
		return MappingUpdate{}, err
	}
	normalized.Revision++
	result.Mapping = normalized
	// 运行时收敛：协议或公网端口变化需关闭旧绑定，等待客户端重新建立。
	if s.runtime != nil {
		if protocolChanged || portChanged || accessChanged {
			if s.runtime.TerminateMapping(id) {
				result.Reason = "已关闭在线绑定；请重新执行客户端命令"
			}
		} else if normalized.Protocol == model.ProtocolHTTP && original.Subdomain != normalized.Subdomain {
			if !s.runtime.UpdateMappingSubdomain(id, normalized.Subdomain) {
				return MappingUpdate{}, fmt.Errorf("%w: 新子域已被在线绑定占用", ErrInvalid)
			}
		}
		if normalized.Enabled != original.Enabled {
			s.runtime.SetMappingEnabled(id, normalized.Enabled)
		}
		if normalized.Anonymous != original.Anonymous {
			s.runtime.SetMappingAnonymous(id, normalized.Anonymous)
		}
	}
	return result, nil
}

func (s *Service) applyMappingPatch(ctx context.Context, m *model.Mapping, p MappingPatch) error {
	if p.Name != nil {
		m.Name = *p.Name
	}
	if p.Group != nil {
		m.Group = *p.Group
	}
	if p.TargetHost != nil {
		m.TargetHost = *p.TargetHost
	}
	if p.TargetPort != nil {
		m.TargetPort = *p.TargetPort
	}
	if p.Protocol != nil {
		m.Protocol = *p.Protocol
	}
	if p.Anonymous != nil {
		m.Anonymous = *p.Anonymous
	}
	if p.Subdomain != nil {
		m.Subdomain = *p.Subdomain
	}
	if p.TCPMode != nil {
		m.TCPMode = *p.TCPMode
	}
	if p.TCPPort != nil {
		if *p.TCPPort > 0 {
			port := *p.TCPPort
			m.TCPPort = &port
		} else {
			m.TCPPort = nil
		}
	}
	if p.TCPAccess != nil {
		m.TCPAccess = *p.TCPAccess
	}
	if p.RewriteHost != nil {
		m.RewriteHost = *p.RewriteHost
	}
	if p.Enabled != nil {
		m.Enabled = *p.Enabled
	}
	return nil
}

// SetMappingEnabled 切换映射开关并同步运行时。
func (s *Service) SetMappingEnabled(ctx context.Context, id, username string, enabled bool) (model.Mapping, error) {
	if _, err := s.Mapping(ctx, id, username); err != nil {
		return model.Mapping{}, err
	}
	m, err := s.store.SetMappingEnabled(ctx, id, enabled)
	if err != nil {
		return model.Mapping{}, err
	}
	if s.runtime != nil {
		s.runtime.SetMappingEnabled(id, enabled)
	}
	return m, nil
}

// DeleteMapping 释放映射预约并终止其在线绑定。
func (s *Service) DeleteMapping(ctx context.Context, id, username string) error {
	if _, err := s.Mapping(ctx, id, username); err != nil {
		return err
	}
	if s.runtime != nil {
		s.runtime.TerminateMapping(id)
	}
	return s.store.DeleteMapping(ctx, id)
}

// SaveTempMapping 把临时隧道在线保存为持久映射。
func (s *Service) SaveTempMapping(ctx context.Context, username, bindingID string, in MappingInput) (model.Mapping, error) {
	if s.runtime == nil {
		return model.Mapping{}, errors.New("运行时未就绪")
	}
	view, ok := s.runtime.BindingView(bindingID)
	if !ok {
		return model.Mapping{}, sql.ErrNoRows
	}
	if view.Username != username || view.MappingID != "" {
		return model.Mapping{}, ErrForbidden
	}
	in.Username = username
	if in.Name == "" {
		in.Name = "saved-" + view.ID[:min(8, len(view.ID))]
	}
	switch view.Type {
	case "http":
		in.Protocol = model.ProtocolHTTP
		in.Subdomain = view.Subdomain
		in.TCPMode = model.TCPModeNone
	case "tcp":
		in.Protocol = model.ProtocolTCP
		if user, err := s.store.User(ctx, username); err == nil && s.portAllowed(user, view.Port) {
			in.TCPMode = model.TCPModeFixed
			in.TCPPort = view.Port
		} else {
			in.TCPMode = model.TCPModeAuto
		}
	default:
		return model.Mapping{}, ErrInvalid
	}
	m, err := s.CreateMapping(ctx, in)
	if err != nil {
		return model.Mapping{}, err
	}
	if err = s.runtime.AdoptMapping(bindingID, m); err != nil {
		_ = s.store.DeleteMapping(ctx, m.ID)
		return model.Mapping{}, err
	}
	return m, nil
}

// Inspect 在服务未启动或期望值损坏时仍允许查看版本，供本机修复。
func (s *Service) Inspect(ctx context.Context) (SettingsView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	records, st, err := s.store.Settings(ctx)
	if err != nil {
		return SettingsView{}, err
	}
	out := SettingsView{State: st}
	if desired, err := s.compose(records); err == nil {
		out.Desired = desired.Describe()
	}
	return out, nil
}

// Backup 在同一数据库连接上排队执行 SQLite 一致性快照。
func (s *Service) Backup(ctx context.Context, path string) error {
	return database.Backup(ctx, s.store.DB, path)
}

// PWAManifestToken 为当前用户的 HTTP 子域清单签发短期票据。
// 浏览器取 manifest 时不带 cookie，只能靠 URL 携带票据；票据不授予会话能力。
func (s *Service) PWAManifestToken(username string) string {
	s.mu.Lock()
	secret := s.current.Config.AppSecretKey
	s.mu.Unlock()
	exp := time.Now().Add(30 * 24 * time.Hour).UnixMilli()
	payload := base64.RawURLEncoding.EncodeToString([]byte(username)) + "." + strconv.FormatInt(exp, 10)
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte("pwa-manifest|" + username + "|" + strconv.FormatInt(exp, 10)))
	return payload + "." + hex.EncodeToString(mac.Sum(nil))
}

// PWAManifestUsername 校验 manifest 票据并返回用户名。
func (s *Service) PWAManifestUsername(token string) (string, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || len(raw) == 0 {
		return "", false
	}
	username := string(raw)
	exp, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || time.Now().UnixMilli() > exp {
		return "", false
	}
	s.mu.Lock()
	secret := s.current.Config.AppSecretKey
	s.mu.Unlock()
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte("pwa-manifest|" + username + "|" + parts[1]))
	want := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(parts[2]), []byte(want)) {
		return "", false
	}
	return username, true
}

// RotateKey 只用于持有离线数据库锁的本机 CLI；全部密文和校验记录同事务更新。
func RotateKey(ctx context.Context, db *sql.DB, previous, next string) error {
	before, err := auth.NewSealer(previous)
	if err != nil {
		return err
	}
	after, err := auth.NewSealer(next)
	if err != nil {
		return err
	}
	if err = VerifyKey(ctx, db, before); err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, "SELECT key,value,key_version FROM settings WHERE key_version<>0")
	if err != nil {
		return err
	}
	changes := map[string][]byte{}
	for rows.Next() {
		var key string
		var value []byte
		var version int
		if err = rows.Scan(&key, &value, &version); err != nil {
			_ = rows.Close()
			return err
		}
		purpose := "setting:" + key + ":v1"
		p, err := before.Open(purpose, value, version)
		if err != nil {
			_ = rows.Close()
			return err
		}
		changes[key] = after.Seal(purpose, p)
		clear(p)
	}
	if err = errors.Join(rows.Err(), rows.Close()); err != nil {
		return err
	}
	for key, value := range changes {
		if _, err = tx.ExecContext(ctx, "UPDATE settings SET value=?,key_version=? WHERE key=?", value, auth.KeyVersion, key); err != nil {
			return err
		}
	}
	certRows, err := tx.QueryContext(ctx, "SELECT id,key_cipher,key_version FROM tls_certificates")
	if err != nil {
		return err
	}
	type certChange struct {
		id     string
		cipher []byte
	}
	var certChanges []certChange
	for certRows.Next() {
		var id string
		var cipherText []byte
		var version int
		if err = certRows.Scan(&id, &cipherText, &version); err != nil {
			_ = certRows.Close()
			return err
		}
		purpose := tlsCertKeyPurpose + ":" + id + ":v1"
		plain, err := before.Open(purpose, cipherText, version)
		if err != nil {
			_ = certRows.Close()
			return err
		}
		certChanges = append(certChanges, certChange{id: id, cipher: after.Seal(purpose, plain)})
		clear(plain)
	}
	if err = errors.Join(certRows.Err(), certRows.Close()); err != nil {
		return err
	}
	for _, c := range certChanges {
		if _, err = tx.ExecContext(ctx, "UPDATE tls_certificates SET key_cipher=?,key_version=? WHERE id=?", c.cipher, auth.KeyVersion, c.id); err != nil {
			return err
		}
	}
	totpRows, err := tx.QueryContext(ctx, "SELECT username,totp_secret,totp_secret_version FROM users WHERE totp_secret IS NOT NULL AND length(totp_secret)>0")
	if err != nil {
		return err
	}
	type totpChange struct {
		username string
		cipher   []byte
	}
	var totpChanges []totpChange
	for totpRows.Next() {
		var username string
		var secret []byte
		var version int
		if err = totpRows.Scan(&username, &secret, &version); err != nil {
			_ = totpRows.Close()
			return err
		}
		plain, err := before.Open("user:"+username+":totp:v1", secret, version)
		if err != nil {
			_ = totpRows.Close()
			return err
		}
		totpChanges = append(totpChanges, totpChange{username: username, cipher: after.Seal("user:"+username+":totp:v1", plain)})
		clear(plain)
	}
	if err = errors.Join(totpRows.Err(), totpRows.Close()); err != nil {
		return err
	}
	for _, c := range totpChanges {
		if _, err = tx.ExecContext(ctx, "UPDATE users SET totp_secret=?,totp_secret_version=? WHERE username=?", c.cipher, auth.KeyVersion, c.username); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE install_key SET verifier=? WHERE id=1", after.Seal(keyPurpose, keyProbe)); err != nil {
		return err
	}
	return tx.Commit()
}

// --- Web 身份与会话 ---

// LoginWeb 校验口令并创建 Web 会话；启用 TOTP 的用户先得到 pending_totp 会话。
func (s *Service) LoginWeb(ctx context.Context, username, password, ip, userAgent string) (model.WebSession, model.User, string, error) {
	select {
	case s.passwordSlots <- struct{}{}:
		defer func() { <-s.passwordSlots }()
	default:
		return model.WebSession{}, model.User{}, "", errors.New("密码校验繁忙")
	}
	user, err := s.store.User(ctx, username)
	if err != nil || !user.IsEnabled() || user.IsExpired() {
		auth.VerifyPassword(s.dummyHash, password) // 等化耗时，避免用户名枚举
		return model.WebSession{}, model.User{}, "", ErrInvalidCredentials
	}
	if !auth.VerifyPassword(user.PasswordHash, password) {
		return model.WebSession{}, model.User{}, "", ErrInvalidCredentials
	}
	level := model.AuthFull
	if user.TOTPEnabled {
		level = model.AuthPendingTOTP
	}
	sess, token, err := s.CreateWebSession(ctx, username, level, ip, userAgent)
	if err != nil {
		return model.WebSession{}, model.User{}, "", err
	}
	return sess, user, token, nil
}

// CreateWebSession 创建可撤销会话，返回明文 token（仅浏览器 cookie 持有）。
func (s *Service) CreateWebSession(ctx context.Context, username, level, ip, userAgent string) (model.WebSession, string, error) {
	now := time.Now().UTC()
	ttl := s.webConfigLocked().SessionTTL
	id, _, err := auth.NewToken()
	if err != nil {
		return model.WebSession{}, "", err
	}
	token, hash, err := auth.NewToken()
	if err != nil {
		return model.WebSession{}, "", err
	}
	sess := model.WebSession{
		ID: id, Username: username, CreatedAt: now, ExpiresAt: now.Add(ttl), LastSeenAt: now,
		IP: ip, UserAgent: truncate(userAgent, 256), AuthLevel: level,
	}
	if level == model.AuthFull {
		sess.ReauthAt = now
	}
	if err := s.store.CreateWebSession(ctx, sess, hash); err != nil {
		return model.WebSession{}, "", err
	}
	return sess, token, nil
}

// TOTPSessionTTL 是完成 TOTP 后的会话有效期。
func (s *Service) TOTPSessionTTL() time.Duration {
	ttl := s.webConfigLocked().TOTPSessionTTL
	if ttl <= 0 {
		return 30 * 24 * time.Hour
	}
	return ttl
}

// ValidateBackup 校验管理员上传的数据库备份（包含 APP_SECRET_KEY 兼容性）。
func (s *Service) ValidateBackup(ctx context.Context, path string) error {
	return database.Validate(ctx, path, func(db *sql.DB) error { return VerifyKey(ctx, db, s.sealer) })
}

// ExtendWebSession 将已完成 TOTP 的会话延长到新的到期时间。
func (s *Service) ExtendWebSession(ctx context.Context, id string, ttl time.Duration) error {
	return s.store.ExtendWebSession(ctx, id, time.Now().UTC().Add(ttl))
}

func (s *Service) webConfigLocked() config.WebConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current.Config.Web
}

// WebSession 按 cookie token 解析会话并校验用户状态；失效时撤销会话。
func (s *Service) WebSession(ctx context.Context, token string) (model.WebSession, model.User, error) {
	if token == "" {
		return model.WebSession{}, model.User{}, ErrUnauthorized
	}
	sess, err := s.store.WebSessionByTokenHash(ctx, auth.TokenDigest(token))
	if err != nil || sess.Revoked || time.Now().After(sess.ExpiresAt) {
		return model.WebSession{}, model.User{}, ErrUnauthorized
	}
	user := s.ActiveUser(ctx, sess.Username)
	if user == nil {
		_ = s.store.RevokeWebSession(ctx, sess.ID)
		return model.WebSession{}, model.User{}, ErrUnauthorized
	}
	if err := s.store.TouchWebSession(ctx, sess.ID, time.Now().UTC()); err == nil {
		sess.LastSeenAt = time.Now().UTC()
	}
	return sess, *user, nil
}

// RotateWebSession 轮换会话标识与 token，返回新 token。
func (s *Service) RotateWebSession(ctx context.Context, sess model.WebSession, level string) (model.WebSession, string, error) {
	newID, _, err := auth.NewToken()
	if err != nil {
		return model.WebSession{}, "", err
	}
	token, hash, err := auth.NewToken()
	if err != nil {
		return model.WebSession{}, "", err
	}
	now := time.Now().UTC()
	reauth := time.Time{}
	if level == model.AuthFull {
		reauth = now
	}
	if err := s.store.RotateWebSession(ctx, sess.ID, newID, hash, level, reauth); err != nil {
		return model.WebSession{}, "", ErrUnauthorized
	}
	sess.ID, sess.AuthLevel, sess.ReauthAt = newID, level, reauth
	return sess, token, nil
}

func (s *Service) RevokeWebSession(ctx context.Context, id string) error {
	return s.store.RevokeWebSession(ctx, id)
}

// RevokeOtherSessions 撤销该用户除 keepID 外的全部 Web 会话。
func (s *Service) RevokeOtherSessions(ctx context.Context, username, keepID string) error {
	return s.store.RevokeUserSessions(ctx, username, keepID)
}

// WebSessions 列出用户设备会话。
func (s *Service) WebSessions(ctx context.Context, username string) ([]model.WebSession, error) {
	list, err := s.store.UserWebSessions(ctx, username)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	out := list[:0]
	for _, sess := range list {
		if sess.Revoked || now.After(sess.ExpiresAt) {
			continue
		}
		out = append(out, sess)
	}
	return out, nil
}

// MarkReauth 记录当前会话的再认证时间。
func (s *Service) MarkReauth(ctx context.Context, id string) error {
	return s.store.SetSessionReauth(ctx, id, time.Now().UTC())
}

// ReauthFresh 报告会话是否在 reauth_ttl 内完成过再认证。
func (s *Service) ReauthFresh(sess model.WebSession) bool {
	if sess.ReauthAt.IsZero() {
		return false
	}
	return time.Since(sess.ReauthAt) <= s.webConfigLocked().ReauthTTL
}

// ChangePassword 校验当前口令后更新密码，并撤销其他 Web 会话。
// ChangePasswordFresh 在会话已完成近期再认证时更新密码，不再重复校验旧密码。
func (s *Service) ChangePasswordFresh(ctx context.Context, username, next, keepSessionID string) error {
	if err := s.EditUser(ctx, username, func(*model.User) error { return nil }, &next); err != nil {
		return err
	}
	return s.RevokeOtherSessions(ctx, username, keepSessionID)
}

// --- 初始化令牌与管理员 ---

// NeedsSetup 报告系统是否还没有管理员。
func (s *Service) NeedsSetup(ctx context.Context) (bool, error) {
	n, err := s.store.CountAdmins(ctx)
	return n == 0, err
}

// EnsureSetupToken 在没有管理员且没有有效令牌时生成一次性令牌；仅返回本次新生成的明文。
func (s *Service) EnsureSetupToken(ctx context.Context) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	needs, err := s.NeedsSetup(ctx)
	if err != nil || !needs {
		return "", false, err
	}
	now := time.Now().UTC()
	if valid, err := s.store.ValidSetupToken(ctx, now); err != nil || valid {
		return "", false, err
	}
	token, hash, err := auth.NewToken()
	if err != nil {
		return "", false, err
	}
	ttl := s.current.Config.Web.SetupTokenTTL
	if err := s.store.PutSetupToken(ctx, hash, now, now.Add(ttl)); err != nil {
		return "", false, err
	}
	return token, true, nil
}

// IssueSetupToken 由本机 CLI 重新签发初始化令牌（覆盖旧令牌）。
func (s *Service) IssueSetupToken(ctx context.Context) (string, time.Time, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	needs, err := s.NeedsSetup(ctx)
	if err != nil {
		return "", time.Time{}, err
	}
	if !needs {
		return "", time.Time{}, ErrSetupClosed
	}
	now := time.Now().UTC()
	token, hash, err := auth.NewToken()
	if err != nil {
		return "", time.Time{}, err
	}
	expires := now.Add(s.current.Config.Web.SetupTokenTTL)
	if err = s.store.PutSetupToken(ctx, hash, now, expires); err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

// SetupAdmin 消费初始化令牌并创建首个管理员。
func (s *Service) SetupAdmin(ctx context.Context, token, username, password string) (model.User, error) {
	if !accountName.MatchString(username) {
		return model.User{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if need, err := s.NeedsSetup(ctx); err != nil {
		return model.User{}, err
	} else if !need {
		return model.User{}, ErrSetupClosed
	}
	now := time.Now().UTC()
	tokenHash := auth.TokenDigest(strings.TrimSpace(token))
	valid, err := s.store.ValidSetupTokenHash(ctx, tokenHash, now)
	if err != nil {
		return model.User{}, err
	}
	if !valid {
		return model.User{}, ErrSetupTokenInvalid
	}
	// 只有有效初始化请求才承担 Argon2id 成本，避免已初始化/错误令牌请求耗尽 CPU。
	hash, err := auth.HashPassword(password)
	if err != nil {
		return model.User{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	u := model.User{Username: username, PasswordHash: hash, Role: "admin", CreatedAt: now}
	if err = s.store.CreateFirstAdmin(ctx, u, tokenHash, now); err != nil {
		if errors.Is(err, repository.ErrInvalidSetupToken) {
			return model.User{}, ErrSetupTokenInvalid
		}
		if errors.Is(err, repository.ErrConflict) {
			return model.User{}, ErrSetupClosed
		}
		return model.User{}, err
	}
	return u, nil
}

// --- TOTP ---

func (s *Service) totpPurpose(username string) string { return "user:" + username + ":totp:v1" }

func (s *Service) decryptTOTP(u model.User) ([]byte, error) {
	if len(u.TOTPSecret) == 0 {
		return nil, ErrTOTPNotEnabled
	}
	return s.sealer.Open(s.totpPurpose(u.Username), u.TOTPSecret, u.TOTPSecretVersion)
}

// BeginTOTPSetup 生成 TOTP 种子（未启用），返回 base32 与 otpauth URL。
func (s *Service) BeginTOTPSetup(ctx context.Context, username string) (string, string, error) {
	u, err := s.store.User(ctx, username)
	if err != nil {
		return "", "", err
	}
	if u.TOTPEnabled {
		return "", "", ErrTOTPEnabled
	}
	raw, encoded, err := auth.NewTOTPSecret()
	if err != nil {
		return "", "", err
	}
	sealed := s.sealer.Seal(s.totpPurpose(username), raw)
	clear(raw)
	if err := s.store.SetTOTPSecret(ctx, username, sealed, auth.KeyVersion); err != nil {
		return "", "", err
	}
	return encoded, auth.TOTPURL("PureTun", username, encoded), nil
}

// EnableTOTP 校验首次验证码，启用 TOTP 并返回一次性恢复码。
func (s *Service) EnableTOTP(ctx context.Context, username, code string) ([]string, error) {
	u, err := s.store.User(ctx, username)
	if err != nil {
		return nil, err
	}
	if u.TOTPEnabled {
		return nil, ErrTOTPEnabled
	}
	secret, err := s.decryptTOTP(u)
	if err != nil {
		return nil, err
	}
	defer clear(secret)
	step, ok := auth.VerifyTOTP(secret, code, time.Now(), 1)
	if !ok {
		return nil, ErrTOTPInvalid
	}
	if err = s.store.EnableTOTP(ctx, username, step); err != nil {
		return nil, err
	}
	codes, hashes, err := auth.GenerateRecoveryCodes(10)
	if err != nil {
		return nil, err
	}
	if err = s.store.ReplaceRecoveryCodes(ctx, username, hashes, time.Now().UTC()); err != nil {
		return nil, err
	}
	return codes, nil
}

// VerifySecondFactor 校验 TOTP 或恢复码；TOTP 时间步与恢复码消费均原子防重放。
func (s *Service) VerifySecondFactor(ctx context.Context, username, code string) error {
	u, err := s.store.User(ctx, username)
	if err != nil {
		return ErrTOTPInvalid
	}
	if !u.TOTPEnabled {
		return ErrTOTPNotEnabled
	}
	secret, err := s.decryptTOTP(u)
	if err != nil {
		return ErrTOTPInvalid
	}
	step, ok := auth.VerifyTOTP(secret, code, time.Now(), 1)
	clear(secret)
	if ok {
		if err := s.store.AdvanceTOTPStep(ctx, username, step); err != nil {
			return ErrTOTPInvalid // 重放或并发使用同一时间步
		}
		return nil
	}
	if strings.Contains(code, "-") || len(strings.TrimSpace(code)) >= 8 {
		used, err := s.store.ConsumeRecoveryCode(ctx, username, auth.RecoveryCodeDigest(code), time.Now().UTC())
		if err != nil {
			return ErrTOTPInvalid
		}
		if used {
			return nil
		}
	}
	return ErrTOTPInvalid
}

// DisableTOTP 校验二级验证后关闭 TOTP 并清空恢复码。
func (s *Service) DisableTOTP(ctx context.Context, username, code string) error {
	if err := s.VerifySecondFactor(ctx, username, code); err != nil {
		return err
	}
	if err := s.store.DisableTOTP(ctx, username); err != nil {
		return err
	}
	return s.store.ReplaceRecoveryCodes(ctx, username, nil, time.Now().UTC())
}

// RecoveryCodeCount 返回未使用的恢复码数量。
func (s *Service) RecoveryCodeCount(ctx context.Context, username string) (int, error) {
	return s.store.RecoveryCodeCount(ctx, username)
}

// RegenerateRecoveryCodes 校验二级验证后重新生成恢复码。
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, username, code string) ([]string, error) {
	if err := s.VerifySecondFactor(ctx, username, code); err != nil {
		return nil, err
	}
	codes, hashes, err := auth.GenerateRecoveryCodes(10)
	if err != nil {
		return nil, err
	}
	if err = s.store.ReplaceRecoveryCodes(ctx, username, hashes, time.Now().UTC()); err != nil {
		return nil, err
	}
	return codes, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// GatewayTTL 返回子域网关会话有效期。
func (s *Service) GatewayTTL() time.Duration { return s.webConfigLocked().GatewayTTL }

// MappingCount 返回用户的映射数量。
func (s *Service) MappingCount(ctx context.Context, username string) (int, error) {
	return s.store.CountMappings(ctx, username)
}

// DatabasePath 返回当前数据库路径，供备份入口使用。
func (s *Service) DatabasePath() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current.Config.DatabasePath
}

// OpenMappingChannel 为 Web SSH/VNC 打开映射绑定的反向通道。
func (s *Service) OpenMappingChannel(ctx context.Context, mappingID string) (net.Conn, error) {
	if s.runtime == nil {
		return nil, ErrForbidden
	}
	return s.runtime.OpenMappingChannel(mappingID)
}

// KnownHost 返回用户为映射确认过的目标 SSH 主机指纹。
func (s *Service) KnownHost(ctx context.Context, username, mappingID string) (model.SSHKnownHost, error) {
	return s.store.KnownHost(ctx, username, mappingID)
}

// SaveKnownHost 在用户明确确认后保存目标主机指纹。
func (s *Service) SaveKnownHost(ctx context.Context, h model.SSHKnownHost) error {
	if h.ConfirmedAt.IsZero() {
		h.ConfirmedAt = time.Now().UTC()
	}
	return s.store.SaveKnownHost(ctx, h)
}

// RDPKnownCert 返回用户为映射确认过的目标 RDP 证书。
func (s *Service) RDPKnownCert(ctx context.Context, username, mappingID string) (model.RDPKnownCert, error) {
	return s.store.RDPKnownCert(ctx, username, mappingID)
}

// SaveRDPKnownCert 在用户明确确认后保存目标 RDP 证书。
func (s *Service) SaveRDPKnownCert(ctx context.Context, c model.RDPKnownCert) error {
	if c.ConfirmedAt.IsZero() {
		c.ConfirmedAt = time.Now().UTC()
	}
	return s.store.SaveRDPKnownCert(ctx, c)
}

// RemoteConfig 返回远程会话并发与空闲限制。
func (s *Service) RemoteConfig() config.RemoteConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current.Config.Remote
}

// MappingStats 返回映射在线状态与绑定累计流量。
func (s *Service) MappingStats(mappingID string) (online bool, bytesIn, bytesOut int64) {
	if s.runtime == nil {
		return false, 0, 0
	}
	return s.runtime.BindingStats(mappingID)
}

// MappingBinding 返回映射当前在线绑定。
func (s *Service) MappingBinding(mappingID string) (session.BindingView, bool) {
	if s.runtime == nil {
		return session.BindingView{}, false
	}
	return s.runtime.MappingBinding(mappingID)
}

// MappingBySubdomain 供 HTTP 网关按 Host 查找映射。
func (s *Service) MappingBySubdomain(ctx context.Context, sub string) (model.Mapping, error) {
	return s.store.MappingBySubdomain(ctx, sub)
}

// validReturnPath 只接受站内相对路径，拒绝协议、主机、控制字符与过长输入。
func validReturnPath(p string) bool {
	if p == "" || len(p) > 2048 || p[0] != '/' || strings.HasPrefix(p, "//") {
		return false
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f || r == '\\' {
			return false
		}
	}
	return true
}

func (s *Service) gatewaySchemeLocked() string {
	if s.current.Config.Listen.HTTPS != "" {
		return "https"
	}
	return "http"
}

// AuthorizeGateway 为映射所有者签发一次性授权码，返回子域回调地址。
// scheme 为空时按服务端 HTTPS 监听配置决定；经由可信反向代理的请求应使用 AuthorizeGatewayWithScheme。
func (s *Service) AuthorizeGateway(ctx context.Context, sess model.WebSession, mappingID, returnPath, rootHost string) (string, error) {
	return s.authorizeGateway(ctx, sess, mappingID, returnPath, rootHost, "")
}

// AuthorizeGatewayWithScheme 使用请求实际协议签发回调地址，供 Caddy 等 TLS 反代使用。
func (s *Service) AuthorizeGatewayWithScheme(ctx context.Context, sess model.WebSession, mappingID, returnPath, rootHost, scheme string) (string, error) {
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("%w: 回调协议无效", ErrInvalid)
	}
	return s.authorizeGateway(ctx, sess, mappingID, returnPath, rootHost, scheme)
}

func (s *Service) authorizeGateway(ctx context.Context, sess model.WebSession, mappingID, returnPath, rootHost, scheme string) (string, error) {
	if !sess.IsFull() {
		return "", ErrUnauthorized
	}
	if !validReturnPath(returnPath) {
		return "", fmt.Errorf("%w: 回跳路径必须是站内相对路径", ErrInvalid)
	}
	m, err := s.store.Mapping(ctx, mappingID)
	if err != nil {
		return "", err
	}
	if m.Username != sess.Username {
		return "", ErrForbidden
	}
	if !m.Enabled {
		return "", fmt.Errorf("%w: 映射已停用", ErrForbidden)
	}
	if m.Protocol != model.ProtocolHTTP || m.Subdomain == "" {
		return "", fmt.Errorf("%w: 仅 HTTP 映射需要网关授权", ErrInvalid)
	}
	token, hash, err := auth.NewToken()
	if err != nil {
		return "", err
	}
	now := time.Now().UTC()
	cfg := s.webConfigLocked()
	if err = s.store.PutGatewayCode(ctx, hash, m.ID, m.Username, sess.ID, returnPath, now, now.Add(cfg.GatewayCodeTTL)); err != nil {
		return "", err
	}
	if scheme == "" {
		scheme = s.gatewaySchemeLocked()
	}
	if rootHost == "" {
		rootHost = s.rootDomainLocked()
	}
	return fmt.Sprintf("%s://%s.%s/__puretun/callback?code=%s", scheme, m.Subdomain, rootHost, token), nil
}

func (s *Service) rootDomainLocked() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current.Config.Domain.Root
}

type gatewayGrant struct {
	Mapping   string `json:"m"`
	Username  string `json:"u"`
	Session   string `json:"s"`
	ExpiresAt int64  `json:"e"`
}

// ConsumeGatewayCode 原子消费授权码并签发子域网关会话 token。
func (s *Service) ConsumeGatewayCode(ctx context.Context, code string) (model.Mapping, string, string, error) {
	mappingID, username, sessionID, returnPath, err := s.store.ConsumeGatewayCode(ctx, auth.TokenDigest(code), time.Now().UTC())
	if err != nil {
		return model.Mapping{}, "", "", ErrGatewayCodeInvalid
	}
	m, err := s.store.Mapping(ctx, mappingID)
	if err != nil || m.Username != username || !m.Enabled {
		return model.Mapping{}, "", "", ErrGatewayCodeInvalid
	}
	grant := gatewayGrant{
		Mapping: mappingID, Username: username, Session: sessionID,
		ExpiresAt: time.Now().Add(s.webConfigLocked().GatewayTTL).Unix(),
	}
	raw, err := json.Marshal(grant)
	if err != nil {
		return model.Mapping{}, "", "", err
	}
	token := base64.RawURLEncoding.EncodeToString(s.sealer.Seal("gateway:v1", raw))
	return m, token, returnPath, nil
}

// GatewayAccess 校验子域网关 token：映射、所有者、用户状态与根会话均需有效。
func (s *Service) GatewayAccess(ctx context.Context, token string) (model.Mapping, model.User, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return model.Mapping{}, model.User{}, ErrUnauthorized
	}
	plain, err := s.sealer.Open("gateway:v1", raw, auth.KeyVersion)
	if err != nil {
		return model.Mapping{}, model.User{}, ErrUnauthorized
	}
	var grant gatewayGrant
	if err := json.Unmarshal(plain, &grant); err != nil {
		return model.Mapping{}, model.User{}, ErrUnauthorized
	}
	clear(plain)
	if time.Now().Unix() >= grant.ExpiresAt {
		return model.Mapping{}, model.User{}, ErrUnauthorized
	}
	m, err := s.store.Mapping(ctx, grant.Mapping)
	if err != nil || !m.Enabled || m.Username != grant.Username {
		return model.Mapping{}, model.User{}, ErrUnauthorized
	}
	user := s.ActiveUser(ctx, grant.Username)
	if user == nil {
		return model.Mapping{}, model.User{}, ErrUnauthorized
	}
	sess, err := s.store.WebSessionByID(ctx, grant.Session)
	if err != nil || sess.Revoked || time.Now().After(sess.ExpiresAt) {
		return model.Mapping{}, model.User{}, ErrUnauthorized
	}
	return m, *user, nil
}

// --- 审计、连接历史与流量汇总 ---

// AuditEvent 描述一次需要留痕的操作；Detail 入库前会脱敏。
type AuditEvent struct {
	Actor      string
	Action     string
	TargetType string
	TargetID   string
	Outcome    string
	IP         string
	Detail     map[string]any
}

var sensitiveKeys = []string{"password", "secret", "token", "credential", "totp", "recovery", "code"}

func redactDetail(detail map[string]any) string {
	if len(detail) == 0 {
		return ""
	}
	clean := make(map[string]any, len(detail))
	for k, v := range detail {
		lower := strings.ToLower(k)
		secret := false
		for _, s := range sensitiveKeys {
			if strings.Contains(lower, s) {
				secret = true
				break
			}
		}
		if secret {
			clean[k] = "[redacted]"
			continue
		}
		if str, ok := v.(string); ok && len(str) > 512 {
			v = str[:512]
		}
		clean[k] = v
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return ""
	}
	return string(raw)
}

// Audit 记录一次操作；失败仅返回错误，不影响主流程（调用方自行决定是否忽略）。
func (s *Service) Audit(ctx context.Context, e AuditEvent) error {
	if e.Actor == "" {
		e.Actor = "system"
	}
	if e.Outcome == "" {
		e.Outcome = "success"
	}
	return s.store.InsertAudit(ctx, model.AuditLog{
		At: time.Now().UTC(), Actor: e.Actor, Action: e.Action, TargetType: e.TargetType,
		TargetID: e.TargetID, Outcome: e.Outcome, IP: e.IP, Detail: redactDetail(e.Detail),
	})
}

// AuditLogs 查询审计记录。
func (s *Service) AuditLogs(ctx context.Context, f repository.AuditFilter) ([]model.AuditLog, int, error) {
	return s.store.AuditLogs(ctx, f)
}

// RecordConnectionClosed 写入连接历史（不包含终端内容与目标凭据）。
func (s *Service) RecordConnectionClosed(conn *session.ConnSession, reason string, bindings int, bytesIn, bytesOut int64) {
	err := s.store.InsertConnectionHistory(context.Background(), model.ConnectionHistory{
		ID: conn.ID, Username: conn.Username, RemoteAddr: conn.RemoteAddr,
		StartedAt: conn.StartedAt, EndedAt: time.Now().UTC(), Reason: reason,
		Bindings: bindings, BytesIn: bytesIn, BytesOut: bytesOut,
	})
	if err != nil {
		return // 历史记录失败不影响连接关闭
	}
}

// ConnectionHistory 查询连接历史。
func (s *Service) ConnectionHistory(ctx context.Context, username string, limit, offset int) ([]model.ConnectionHistory, int, error) {
	return s.store.ConnectionHistory(ctx, username, limit, offset)
}

// TrafficTop 返回指定天数内按用户聚合的流量。
func (s *Service) TrafficTop(ctx context.Context, days, limit int) ([]model.TrafficDaily, error) {
	from := time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02")
	return s.store.TrafficTop(ctx, from, limit)
}

// RunTraffic 周期把在线绑定的增量流量写入日汇总，直至 ctx 取消。
func (s *Service) RunTraffic(ctx context.Context) {
	last := map[string]session.TrafficBinding{}
	interval := time.Minute
	if cfg, err := s.SettingsCached(); err == nil {
		interval = cfg.Traffic.FlushInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			s.flushTraffic(last)
			return
		case <-ticker.C:
			s.flushTraffic(last)
		}
	}
}

func (s *Service) flushTraffic(last map[string]session.TrafficBinding) {
	if s.runtime == nil {
		return
	}
	day := time.Now().UTC().Format("2006-01-02")
	current := s.runtime.BindingsSnapshot()
	seen := make(map[string]struct{}, len(current))
	for _, b := range current {
		seen[b.BindingID] = struct{}{}
		prev := last[b.BindingID]
		din, dout := b.BytesIn-prev.BytesIn, b.BytesOut-prev.BytesOut
		if din < 0 {
			din = 0
		}
		if dout < 0 {
			dout = 0
		}
		if din > 0 || dout > 0 {
			if err := s.store.UpsertTraffic(context.Background(), day, b.Username, b.MappingID, din, dout); err == nil {
				last[b.BindingID] = b
			}
			continue
		}
		last[b.BindingID] = b
	}
	for id := range last {
		if _, ok := seen[id]; !ok {
			delete(last, id)
		}
	}
}

// RunMaintenance 周期清理超过保留期的审计、连接历史与流量汇总。
func (s *Service) RunMaintenance(ctx context.Context) {
	clean := func() {
		cfg, err := s.SettingsCached()
		if err != nil {
			return
		}
		now := time.Now().UTC()
		_ = s.store.CleanupRetention(ctx,
			now.AddDate(0, 0, -cfg.Retention.AuditDays),
			now.AddDate(0, 0, -cfg.Retention.ConnectionDays),
			now.AddDate(0, 0, -cfg.Retention.TrafficDays))
	}
	clean()
	ticker := time.NewTicker(6 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			clean()
		}
	}
}
