// Package service 在 CLI、SSH 与 Web 路由间共享业务规则。
package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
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
	ErrInvalid       = errors.New("输入无效")
	ErrForbidden     = errors.New("无权限")
	ErrQuota         = errors.New("配额已用尽")
	ErrMappingOnline = errors.New("映射已有在线绑定")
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
	return &Service{store: repository.Store{DB: db}, base: base, sealer: sealer, passwordSlots: make(chan struct{}, 4)}, nil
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
	applyNow := s.started && st.Status == "applied" && (key == "session.default_duration" || key == "account_defaults.default_expiry")
	if err = s.store.Set(ctx, rev, key, store, applyNow); err != nil {
		return SettingsView{}, err
	}
	if applyNow {
		s.current = l
	}
	return s.settings(ctx)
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
	if err := validUser(u); err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, err := s.store.User(ctx, u.Username); err == nil {
		u.Role = old.Role
		u.CreatedAt = old.CreatedAt
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if u.Role == "" {
		u.Role = "user"
	}
	u.PasswordHash = hash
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
	if err = edit(&u); err != nil {
		return err
	}
	if err = validUser(u); err != nil {
		return err
	}
	if password != nil {
		u.PasswordHash = hash
	}
	if err = s.store.PutUser(ctx, u); err != nil {
		return err
	}
	if s.runtime != nil && (!u.IsEnabled() || u.IsExpired()) {
		s.runtime.CloseUserConnections(name)
	}
	return nil
}
func (s *Service) DeleteUser(ctx context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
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
	Username   string `json:"username"`
	Name       string `json:"name"`
	Group      string `json:"group"`
	Protocol   string `json:"protocol"`
	TargetHost string `json:"target_host"`
	TargetPort int    `json:"target_port"`
	Anonymous  bool   `json:"anonymous"`
	Subdomain  string `json:"subdomain"`
	TCPMode    string `json:"tcp_mode"`
	TCPPort    int    `json:"tcp_port"`
	Enabled    *bool  `json:"enabled,omitempty"`
}

// MappingPatch 是映射更新输入；nil 表示不修改。
type MappingPatch struct {
	Name       *string `json:"name"`
	Group      *string `json:"group"`
	TargetHost *string `json:"target_host"`
	TargetPort *int    `json:"target_port"`
	Protocol   *string `json:"protocol"`
	Anonymous  *bool   `json:"anonymous"`
	Subdomain  *string `json:"subdomain"`
	TCPMode    *string `json:"tcp_mode"`
	TCPPort    *int    `json:"tcp_port"`
	Enabled    *bool   `json:"enabled"`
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
		if m.Subdomain == "" {
			sub, err := s.uniqueSubdomain(ctx)
			if err != nil {
				return m, err
			}
			m.Subdomain = sub
		}
		if !validSubdomain(m.Subdomain) {
			return m, fmt.Errorf("%w: 子域不合法或属于保留名", ErrInvalid)
		}
		m.TCPMode, m.TCPPort = model.TCPModeNone, nil
	case model.ProtocolTCP:
		m.Subdomain = ""
		if m.TCPMode == "" {
			m.TCPMode = model.TCPModeAuto
		}
		if m.TCPMode == model.TCPModeNone {
			return m, fmt.Errorf("%w: tcp 映射必须公开 TCP 入口", ErrInvalid)
		}
		if !s.AllowTCP(user) {
			return m, fmt.Errorf("%w: 用户未获准公开原生 TCP", ErrForbidden)
		}
	default:
		m.Subdomain = ""
		if m.TCPMode == "" {
			m.TCPMode = model.TCPModeNone
		}
		if m.TCPMode == model.TCPModeAuto || m.TCPMode == model.TCPModeFixed {
			if !s.AllowTCP(user) {
				return m, fmt.Errorf("%w: 用户未获准公开原生 TCP", ErrForbidden)
			}
		}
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
		TCPMode: in.TCPMode, Revision: 1, CreatedAt: now, UpdatedAt: now,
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
	// 无法热改的差异：协议、固定端口、声明目标变化都要求客户端重建命令。
	protocolChanged := original.Protocol != normalized.Protocol
	portChanged := (original.TCPPort == nil) != (normalized.TCPPort == nil) ||
		(original.TCPPort != nil && normalized.TCPPort != nil && *original.TCPPort != *normalized.TCPPort)
	if protocolChanged || portChanged {
		result.RestartRequired = true
		result.Reason = "协议或公网端口已变化，请重新执行客户端命令"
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
		if protocolChanged || portChanged {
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
	if _, err = tx.ExecContext(ctx, "UPDATE install_key SET verifier=? WHERE id=1", after.Seal(keyPurpose, keyProbe)); err != nil {
		return err
	}
	return tx.Commit()
}
