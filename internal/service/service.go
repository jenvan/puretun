// Package service 在 CLI、SSH 与未来的 Web 路由间共享业务规则。
package service

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/jenvan/puretun/internal/auth"
	"github.com/jenvan/puretun/internal/config"
	"github.com/jenvan/puretun/internal/database"
	"github.com/jenvan/puretun/internal/model"
	"github.com/jenvan/puretun/internal/repository"
)

var ErrInvalid = errors.New("输入无效")
var accountName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,63}$`)
var subdomain = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

const keyPurpose = "install-key:v1"

var keyProbe = []byte("puretun-installation-key")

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

func validUser(u model.User) error {
	if !accountName.MatchString(u.Account) || len(u.Note) > 2048 || u.Duration < 0 || u.Expiry < 0 || u.FixedSubdomain != "" && !subdomain.MatchString(u.FixedSubdomain) {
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
	if old, err := s.store.User(ctx, u.Account); err == nil {
		u.Role = old.Role
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if u.Role == "" {
		u.Role = "user"
	}
	u.PasswordHash = hash
	u.CreatedAt = time.Now().UTC()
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
	return s.store.PutUser(ctx, u)
}
func (s *Service) DeleteUser(ctx context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.store.DeleteUser(ctx, name)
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
