// Package repository 封装持久化业务实体和事务。
package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jenvan/puretun/internal/model"
)

var (
	ErrConflict       = errors.New("版本冲突，请刷新后重试")
	ErrQuota          = errors.New("配额已用尽")
	ErrSubdomainTaken = errors.New("子域已被占用")
	ErrPortTaken      = errors.New("端口已被占用")
)

type Store struct{ DB *sql.DB }
type rowScanner interface{ Scan(...any) error }

const userColumns = "username,password_hash,role,enabled,duration_ns,allowed_ports,expiry_ns,note,created_at,max_connections,max_mappings,allow_tcp,allow_egress,totp_secret,totp_secret_version,totp_enabled,totp_last_step,allow_http,subdomain_prefix"

func scanUser(s rowScanner) (model.User, error) {
	var u model.User
	var enabled bool
	var ports string
	var created int64
	var maxConns, maxMaps, allowTCP, allowEgress, allowHTTP sql.NullInt64
	var secret []byte
	if err := s.Scan(&u.Username, &u.PasswordHash, &u.Role, &enabled, &u.Duration, &ports, &u.Expiry, &u.Note, &created, &maxConns, &maxMaps, &allowTCP, &allowEgress, &secret, &u.TOTPSecretVersion, &u.TOTPEnabled, &u.TOTPLastStep, &allowHTTP, &u.SubdomainPrefix); err != nil {
		return u, err
	}
	if allowEgress.Valid {
		v := allowEgress.Int64 != 0
		u.AllowEgress = &v
	}
	if allowHTTP.Valid {
		v := allowHTTP.Int64 != 0
		u.AllowHTTP = &v
	}
	u.TOTPSecret = secret
	u.Enabled = &enabled
	u.CreatedAt = time.Unix(0, created).UTC()
	if maxConns.Valid {
		v := int(maxConns.Int64)
		u.MaxConnections = &v
	}
	if maxMaps.Valid {
		v := int(maxMaps.Int64)
		u.MaxMappings = &v
	}
	if allowTCP.Valid {
		v := allowTCP.Int64 != 0
		u.AllowTCP = &v
	}
	return u, json.Unmarshal([]byte(ports), &u.AllowedPorts)
}

func (s Store) User(ctx context.Context, name string) (model.User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, "SELECT "+userColumns+" FROM users WHERE username=?", name))
}
func (s Store) Users(ctx context.Context) ([]model.User, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+userColumns+" FROM users ORDER BY username")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []model.User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	return users, rows.Err()
}

func nullableInt(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

func nullableBool(v *bool) any {
	if v == nil {
		return nil
	}
	if *v {
		return 1
	}
	return 0
}

func (s Store) PutUser(ctx context.Context, u model.User) error {
	ports := u.AllowedPorts
	if ports == nil {
		ports = []int{}
	}
	jsonPorts, err := json.Marshal(ports)
	if err != nil {
		return err
	}
	var secret any
	if len(u.TOTPSecret) > 0 {
		secret = u.TOTPSecret
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO users (`+userColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(username) DO UPDATE SET password_hash=excluded.password_hash, role=excluded.role, enabled=excluded.enabled,
 duration_ns=excluded.duration_ns, allowed_ports=excluded.allowed_ports, expiry_ns=excluded.expiry_ns, note=excluded.note,
 created_at=excluded.created_at, max_connections=excluded.max_connections, max_mappings=excluded.max_mappings,
 allow_tcp=excluded.allow_tcp, allow_egress=excluded.allow_egress, totp_secret=excluded.totp_secret,
 totp_secret_version=excluded.totp_secret_version, totp_enabled=excluded.totp_enabled, totp_last_step=excluded.totp_last_step,
 allow_http=excluded.allow_http, subdomain_prefix=excluded.subdomain_prefix`,
		u.Username, u.PasswordHash, u.Role, u.IsEnabled(), u.Duration, string(jsonPorts), u.Expiry, u.Note, u.CreatedAt.UnixNano(),
		nullableInt(u.MaxConnections), nullableInt(u.MaxMappings), nullableBool(u.AllowTCP), nullableBool(u.AllowEgress),
		secret, u.TOTPSecretVersion, u.TOTPEnabled, u.TOTPLastStep, nullableBool(u.AllowHTTP), u.SubdomainPrefix)
	return err
}
func (s Store) DeleteUser(ctx context.Context, name string) error {
	result, err := s.DB.ExecContext(ctx, "DELETE FROM users WHERE username=?", name)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
}

const keyColumns = "id,username,name,algorithm,public_key,fingerprint,enabled,created_at"

func scanKey(s rowScanner) (model.SSHKey, error) {
	var k model.SSHKey
	var created int64
	if err := s.Scan(&k.ID, &k.Username, &k.Name, &k.Algorithm, &k.PublicKey, &k.Fingerprint, &k.Enabled, &created); err != nil {
		return k, err
	}
	k.CreatedAt = time.Unix(0, created).UTC()
	return k, nil
}

func (s Store) AddSSHKey(ctx context.Context, k model.SSHKey) error {
	_, err := s.DB.ExecContext(ctx, "INSERT INTO ssh_keys(username,name,algorithm,public_key,fingerprint,enabled,created_at) VALUES(?,?,?,?,?,?,?)",
		k.Username, k.Name, k.Algorithm, k.PublicKey, k.Fingerprint, k.Enabled, k.CreatedAt.UnixNano())
	return err
}

func (s Store) SSHKeys(ctx context.Context, username string) ([]model.SSHKey, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+keyColumns+" FROM ssh_keys WHERE username=? ORDER BY name", username)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []model.SSHKey{}
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

func (s Store) SSHKeyByFingerprint(ctx context.Context, username, fingerprint string) (model.SSHKey, error) {
	return scanKey(s.DB.QueryRowContext(ctx, "SELECT "+keyColumns+" FROM ssh_keys WHERE username=? AND fingerprint=? AND enabled=1", username, fingerprint))
}

func (s Store) DeleteSSHKey(ctx context.Context, username, name string) error {
	result, err := s.DB.ExecContext(ctx, "DELETE FROM ssh_keys WHERE username=? AND name=?", username, name)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
}

const mappingKeyColumns = "id,mapping_id,name,algorithm,public_key,fingerprint,enabled,created_at"

func scanMappingKey(s rowScanner) (model.MappingKey, error) {
	var k model.MappingKey
	var created int64
	if err := s.Scan(&k.ID, &k.MappingID, &k.Name, &k.Algorithm, &k.PublicKey, &k.Fingerprint, &k.Enabled, &created); err != nil {
		return k, err
	}
	k.CreatedAt = time.Unix(0, created).UTC()
	return k, nil
}

func (s Store) MappingKeys(ctx context.Context, mappingID string) ([]model.MappingKey, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+mappingKeyColumns+" FROM mapping_keys WHERE mapping_id=? ORDER BY id", mappingID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []model.MappingKey{}
	for rows.Next() {
		k, err := scanMappingKey(rows)
		if err != nil {
			return nil, err
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

func (s Store) AddMappingKey(ctx context.Context, k model.MappingKey) error {
	_, err := s.DB.ExecContext(ctx, "INSERT INTO mapping_keys(mapping_id,name,algorithm,public_key,fingerprint,enabled,created_at) VALUES(?,?,?,?,?,?,?)",
		k.MappingID, k.Name, k.Algorithm, k.PublicKey, k.Fingerprint, k.Enabled, k.CreatedAt.UnixNano())
	return err
}

func (s Store) DeleteMappingKey(ctx context.Context, mappingID string, id int64) error {
	result, err := s.DB.ExecContext(ctx, "DELETE FROM mapping_keys WHERE id=? AND mapping_id=?", id, mappingID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
}

// MappingKeyByFingerprint 返回启用映射密钥所属的映射；只返回启用密钥。
func (s Store) MappingKeyByFingerprint(ctx context.Context, fingerprint string) (model.Mapping, error) {
	return scanMapping(s.DB.QueryRowContext(ctx,
		"SELECT "+mappingColumns+" FROM mappings WHERE id=(SELECT mapping_id FROM mapping_keys WHERE fingerprint=? AND enabled=1)", fingerprint))
}

// MappingKeyFingerprintExists 报告指纹是否已用于映射公钥。
func (s Store) MappingKeyFingerprintExists(ctx context.Context, fingerprint string) (bool, error) {
	var exists bool
	err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM mapping_keys WHERE fingerprint=?)", fingerprint).Scan(&exists)
	return exists, err
}

// KeyFingerprintInUse 报告指纹是否已用于用户公钥或映射公钥。
func (s Store) KeyFingerprintInUse(ctx context.Context, fingerprint string) (bool, error) {
	var exists bool
	err := s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM ssh_keys WHERE fingerprint=?) OR EXISTS(SELECT 1 FROM mapping_keys WHERE fingerprint=?)", fingerprint, fingerprint).Scan(&exists)
	return exists, err
}

const mappingColumns = "id,username,name,group_name,protocol,target_host,target_port,enabled,anonymous,subdomain,tcp_mode,tcp_port,tcp_access,rewrite_host,revision,created_at,updated_at"

func scanMapping(s rowScanner) (model.Mapping, error) {
	var m model.Mapping
	var sub sql.NullString
	var port sql.NullInt64
	var created, updated int64
	if err := s.Scan(&m.ID, &m.Username, &m.Name, &m.Group, &m.Protocol, &m.TargetHost, &m.TargetPort,
		&m.Enabled, &m.Anonymous, &sub, &m.TCPMode, &port, &m.TCPAccess, &m.RewriteHost, &m.Revision, &created, &updated); err != nil {
		return m, err
	}
	m.Subdomain = sub.String
	if port.Valid {
		v := int(port.Int64)
		m.TCPPort = &v
	}
	m.CreatedAt = time.Unix(0, created).UTC()
	m.UpdatedAt = time.Unix(0, updated).UTC()
	return m, nil
}

func (s Store) MappingBySubdomain(ctx context.Context, sub string) (model.Mapping, error) {
	return scanMapping(s.DB.QueryRowContext(ctx, "SELECT "+mappingColumns+" FROM mappings WHERE subdomain=?", sub))
}

func (s Store) Mapping(ctx context.Context, id string) (model.Mapping, error) {
	return scanMapping(s.DB.QueryRowContext(ctx, "SELECT "+mappingColumns+" FROM mappings WHERE id=?", id))
}

func (s Store) MappingsByUser(ctx context.Context, username string) ([]model.Mapping, error) {
	return s.mappings(ctx, "SELECT "+mappingColumns+" FROM mappings WHERE username=? ORDER BY protocol,name", username)
}

func (s Store) AllMappings(ctx context.Context) ([]model.Mapping, error) {
	return s.mappings(ctx, "SELECT "+mappingColumns+" FROM mappings ORDER BY username,protocol,name")
}

func (s Store) mappings(ctx context.Context, query string, args ...any) ([]model.Mapping, error) {
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.Mapping{}
	for rows.Next() {
		m, err := scanMapping(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s Store) CountMappings(ctx context.Context, username string) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM mappings WHERE username=?", username).Scan(&n)
	return n, err
}

func nullText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// CreateMapping 在事务中校验配额、预约冲突后写入。
func (s Store) CreateMapping(ctx context.Context, m model.Mapping, maxMappings int) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var count int
	if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM mappings WHERE username=?", m.Username).Scan(&count); err != nil {
		return err
	}
	if count >= maxMappings {
		return ErrQuota
	}
	if err = checkReserved(ctx, tx, m, ""); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO mappings("+mappingColumns+") VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		m.ID, m.Username, m.Name, m.Group, m.Protocol, m.TargetHost, m.TargetPort, m.Enabled, m.Anonymous,
		nullText(m.Subdomain), m.TCPMode, nullableInt(m.TCPPort), m.TCPAccess, m.RewriteHost, m.Revision, m.CreatedAt.UnixNano(), m.UpdatedAt.UnixNano())
	if err != nil {
		return err
	}
	return tx.Commit()
}

// UpdateMapping 按 revision 做乐观并发控制；资源预约冲突返回明确错误。
func (s Store) UpdateMapping(ctx context.Context, m model.Mapping, expected int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = checkReserved(ctx, tx, m, m.ID); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE mappings SET name=?, group_name=?, protocol=?, target_host=?, target_port=?,
 enabled=?, anonymous=?, subdomain=?, tcp_mode=?, tcp_port=?, tcp_access=?, rewrite_host=?, revision=revision+1, updated_at=? WHERE id=? AND revision=?`,
		m.Name, m.Group, m.Protocol, m.TargetHost, m.TargetPort, m.Enabled, m.Anonymous, nullText(m.Subdomain),
		m.TCPMode, nullableInt(m.TCPPort), m.TCPAccess, m.RewriteHost, m.UpdatedAt.UnixNano(), m.ID, expected)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	return tx.Commit()
}

func (s Store) SetMappingEnabled(ctx context.Context, id string, enabled bool) (model.Mapping, error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return model.Mapping{}, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE mappings SET enabled=?, revision=revision+1, updated_at=? WHERE id=?", enabled, time.Now().UnixNano(), id)
	if err != nil {
		return model.Mapping{}, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return model.Mapping{}, err
	}
	if n != 1 {
		return model.Mapping{}, sql.ErrNoRows
	}
	m, err := scanMapping(tx.QueryRowContext(ctx, "SELECT "+mappingColumns+" FROM mappings WHERE id=?", id))
	if err != nil {
		return model.Mapping{}, err
	}
	return m, tx.Commit()
}

func (s Store) DeleteMapping(ctx context.Context, id string) error {
	result, err := s.DB.ExecContext(ctx, "DELETE FROM mappings WHERE id=?", id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
}

func checkReserved(ctx context.Context, tx *sql.Tx, m model.Mapping, excludeID string) error {
	if m.Subdomain != "" {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM mappings WHERE subdomain=? AND id<>?", m.Subdomain, excludeID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrSubdomainTaken
		}
	}
	if m.TCPPort != nil {
		var n int
		if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM mappings WHERE tcp_port=? AND id<>?", *m.TCPPort, excludeID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return ErrPortTaken
		}
	}
	return nil
}

type Setting struct {
	Data       []byte
	KeyVersion int
}
type State struct {
	Revision        int64  `json:"revision"`
	AppliedRevision int64  `json:"applied_revision"`
	Status          string `json:"status"`
}

func (s Store) Settings(ctx context.Context) (map[string]Setting, State, error) {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, State{}, err
	}
	defer tx.Rollback()
	var st State
	if err = tx.QueryRowContext(ctx, "SELECT revision,applied_revision,status FROM settings_state WHERE id=1").Scan(&st.Revision, &st.AppliedRevision, &st.Status); err != nil {
		return nil, st, err
	}
	rows, err := tx.QueryContext(ctx, "SELECT key,value,key_version FROM settings")
	if err != nil {
		return nil, st, err
	}
	defer rows.Close()
	out := map[string]Setting{}
	for rows.Next() {
		var k string
		var v Setting
		if err = rows.Scan(&k, &v.Data, &v.KeyVersion); err != nil {
			return nil, st, err
		}
		out[k] = v
	}
	if err = rows.Err(); err != nil {
		return nil, st, err
	}
	return out, st, tx.Commit()
}
func (s Store) Set(ctx context.Context, rev int64, key string, value *Setting, applyNow bool) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	statement := "UPDATE settings_state SET revision=revision+1,status='pending' WHERE id=1 AND revision=?"
	if applyNow {
		statement = "UPDATE settings_state SET revision=revision+1,applied_revision=revision+1,status='applied' WHERE id=1 AND revision=?"
	}
	r, err := tx.ExecContext(ctx, statement, rev)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	if value == nil {
		_, err = tx.ExecContext(ctx, "DELETE FROM settings WHERE key=?", key)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO settings(key,value,key_version) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,key_version=excluded.key_version`, key, value.Data, value.KeyVersion)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (s Store) Finish(ctx context.Context, rev int64, ok bool) error {
	var r sql.Result
	var err error
	if ok {
		r, err = s.DB.ExecContext(ctx, "UPDATE settings_state SET status='applied',applied_revision=? WHERE id=1 AND revision=?", rev, rev)
	} else {
		r, err = s.DB.ExecContext(ctx, "UPDATE settings_state SET status='failed' WHERE id=1 AND revision=?", rev)
	}
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}

// --- Web 身份、会话与 TOTP ---

// SetTOTPSecret 保存（尚未启用的）TOTP 种子密文。
func (s Store) SetTOTPSecret(ctx context.Context, username string, secret []byte, version int) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE users SET totp_secret=?, totp_secret_version=?, totp_enabled=0, totp_last_step=0 WHERE username=?", secret, version, username)
	return err
}

// EnableTOTP 在验证通过后启用 TOTP 并推进时间步。
func (s Store) EnableTOTP(ctx context.Context, username string, step int64) error {
	result, err := s.DB.ExecContext(ctx, "UPDATE users SET totp_enabled=1, totp_last_step=? WHERE username=? AND totp_secret IS NOT NULL", step, username)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
}

// DisableTOTP 清除 TOTP 种子与启用状态。
func (s Store) DisableTOTP(ctx context.Context, username string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE users SET totp_secret=NULL, totp_secret_version=0, totp_enabled=0, totp_last_step=0 WHERE username=?", username)
	return err
}

// AdvanceTOTPStep 原子推进最后成功时间步；已用过的步或更早的步返回 ErrConflict。
func (s Store) AdvanceTOTPStep(ctx context.Context, username string, step int64) error {
	result, err := s.DB.ExecContext(ctx, "UPDATE users SET totp_last_step=? WHERE username=? AND totp_enabled=1 AND totp_last_step < ?", step, username, step)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}

func (s Store) CountAdmins(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE role='admin'").Scan(&n)
	return n, err
}

// CountActiveAdmins 只统计启用且未过期的管理员，用于最后管理员保护。
func (s Store) CountActiveAdmins(ctx context.Context, now time.Time) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE role='admin' AND enabled=1 AND (expiry_ns=0 OR created_at + expiry_ns > ?)", now.UnixNano()).Scan(&n)
	return n, err
}

// CreateFirstAdmin 在没有任何管理员时创建管理员并原子消费初始化令牌。
func (s Store) CreateFirstAdmin(ctx context.Context, u model.User, tokenHash string, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var admins int
	if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM users WHERE role='admin'").Scan(&admins); err != nil {
		return err
	}
	if admins > 0 {
		return ErrConflict
	}
	result, err := tx.ExecContext(ctx, "UPDATE setup_tokens SET used_at=? WHERE id=1 AND token_hash=? AND used_at IS NULL AND expires_at>?", now.UnixNano(), tokenHash, now.UnixNano())
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrInvalidSetupToken
	}
	ports := u.AllowedPorts
	if ports == nil {
		ports = []int{}
	}
	jsonPorts, err := json.Marshal(ports)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO users(username,password_hash,role,enabled,duration_ns,allowed_ports,expiry_ns,note,created_at,max_connections,max_mappings,allow_tcp)
 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, u.Username, u.PasswordHash, "admin", true, u.Duration, string(jsonPorts), u.Expiry, u.Note, u.CreatedAt.UnixNano(), nil, nil, nil)
	if err != nil {
		return err
	}
	return tx.Commit()
}

var ErrInvalidSetupToken = errors.New("初始化令牌无效、已使用或已过期")

func (s Store) PutSetupToken(ctx context.Context, tokenHash string, now, expires time.Time) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO setup_tokens(id,token_hash,created_at,expires_at,used_at) VALUES(1,?,?,?,NULL)
 ON CONFLICT(id) DO UPDATE SET token_hash=excluded.token_hash, created_at=excluded.created_at, expires_at=excluded.expires_at, used_at=NULL`,
		tokenHash, now.UnixNano(), expires.UnixNano())
	return err
}

// ValidSetupToken 报告是否存在未使用且未过期的初始化令牌。
func (s Store) ValidSetupToken(ctx context.Context, now time.Time) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM setup_tokens WHERE id=1 AND used_at IS NULL AND expires_at>?", now.UnixNano()).Scan(&n)
	return n == 1, err
}

// ValidSetupTokenHash 校验提交的初始化令牌是否匹配当前有效令牌，但不消费它。
func (s Store) ValidSetupTokenHash(ctx context.Context, tokenHash string, now time.Time) (bool, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM setup_tokens WHERE id=1 AND token_hash=? AND used_at IS NULL AND expires_at>?", tokenHash, now.UnixNano()).Scan(&n)
	return n == 1, err
}

const sessionColumns = "id,username,created_at,expires_at,last_seen_at,reauth_at,ip,user_agent,auth_level,revoked"

func scanSession(s rowScanner) (model.WebSession, error) {
	var out model.WebSession
	var created, expires, last, reauth int64
	if err := s.Scan(&out.ID, &out.Username, &created, &expires, &last, &reauth, &out.IP, &out.UserAgent, &out.AuthLevel, &out.Revoked); err != nil {
		return out, err
	}
	out.CreatedAt = time.Unix(0, created).UTC()
	out.ExpiresAt = time.Unix(0, expires).UTC()
	out.LastSeenAt = time.Unix(0, last).UTC()
	out.ReauthAt = time.Unix(0, reauth).UTC()
	return out, nil
}

func (s Store) CreateWebSession(ctx context.Context, sess model.WebSession, tokenHash string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO web_sessions(id,token_hash,username,created_at,expires_at,last_seen_at,reauth_at,ip,user_agent,auth_level,revoked)
 VALUES(?,?,?,?,?,?,?,?,?,?,0)`, sess.ID, tokenHash, sess.Username, sess.CreatedAt.UnixNano(), sess.ExpiresAt.UnixNano(),
		sess.LastSeenAt.UnixNano(), sess.ReauthAt.UnixNano(), sess.IP, sess.UserAgent, sess.AuthLevel)
	return err
}

func (s Store) WebSessionByTokenHash(ctx context.Context, tokenHash string) (model.WebSession, error) {
	return scanSession(s.DB.QueryRowContext(ctx, "SELECT "+sessionColumns+" FROM web_sessions WHERE token_hash=?", tokenHash))
}

func (s Store) WebSessionByID(ctx context.Context, id string) (model.WebSession, error) {
	return scanSession(s.DB.QueryRowContext(ctx, "SELECT "+sessionColumns+" FROM web_sessions WHERE id=?", id))
}

func (s Store) TouchWebSession(ctx context.Context, id string, now time.Time) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE web_sessions SET last_seen_at=? WHERE id=? AND revoked=0", now.UnixNano(), id)
	return err
}

// RotateWebSession 登录/再认证/权限变化时轮换会话标识与 token。
func (s Store) RotateWebSession(ctx context.Context, id, newID, newHash string, level string, reauthAt time.Time) error {
	result, err := s.DB.ExecContext(ctx, "UPDATE web_sessions SET id=?, token_hash=?, auth_level=?, reauth_at=? WHERE id=? AND revoked=0", newID, newHash, level, reauthAt.UnixNano(), id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}

// ExtendWebSession 延长会话到期时间；TOTP 完整登录后使用较长 TTL。
func (s Store) ExtendWebSession(ctx context.Context, id string, expiresAt time.Time) error {
	result, err := s.DB.ExecContext(ctx, "UPDATE web_sessions SET expires_at=? WHERE id=? AND revoked=0", expiresAt.UnixNano(), id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	return nil
}

func (s Store) SetSessionReauth(ctx context.Context, id string, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE web_sessions SET reauth_at=? WHERE id=? AND revoked=0", at.UnixNano(), id)
	return err
}

func (s Store) RevokeWebSession(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE web_sessions SET revoked=1 WHERE id=?", id)
	return err
}

// RevokeUserSessions 撤销用户全部会话；exceptID 可保留当前会话。
func (s Store) RevokeUserSessions(ctx context.Context, username, exceptID string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE web_sessions SET revoked=1 WHERE username=? AND id<>? AND revoked=0", username, exceptID)
	return err
}

func (s Store) UserWebSessions(ctx context.Context, username string) ([]model.WebSession, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+sessionColumns+" FROM web_sessions WHERE username=? ORDER BY last_seen_at DESC", username)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.WebSession{}
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	return out, rows.Err()
}

// ReplaceRecoveryCodes 用新一批恢复码替换旧恢复码。
func (s Store) ReplaceRecoveryCodes(ctx context.Context, username string, hashes []string, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM totp_recovery_codes WHERE username=?", username); err != nil {
		return err
	}
	for _, h := range hashes {
		if _, err = tx.ExecContext(ctx, "INSERT INTO totp_recovery_codes(code_hash,username,created_at,used_at) VALUES(?,?,?,NULL)", h, username, now.UnixNano()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ConsumeRecoveryCode 原子消费一个未使用的恢复码。
func (s Store) ConsumeRecoveryCode(ctx context.Context, username, hash string, now time.Time) (bool, error) {
	result, err := s.DB.ExecContext(ctx, "UPDATE totp_recovery_codes SET used_at=? WHERE username=? AND code_hash=? AND used_at IS NULL", now.UnixNano(), username, hash)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s Store) RecoveryCodeCount(ctx context.Context, username string) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM totp_recovery_codes WHERE username=? AND used_at IS NULL", username).Scan(&n)
	return n, err
}

// --- 私有 HTTP 网关授权码 ---

// PutGatewayCode 保存一次性授权码摘要，并顺带清理过期记录。
func (s Store) PutGatewayCode(ctx context.Context, codeHash, mappingID, username, sessionID, returnPath string, now, expires time.Time) error {
	if _, err := s.DB.ExecContext(ctx, "DELETE FROM gateway_codes WHERE expires_at<?", now.Add(-time.Hour).UnixNano()); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO gateway_codes(code_hash,mapping_id,username,session_id,return_path,created_at,expires_at,used_at)
 VALUES(?,?,?,?,?,?,?,NULL)`, codeHash, mappingID, username, sessionID, returnPath, now.UnixNano(), expires.UnixNano())
	return err
}

// ConsumeGatewayCode 原子消费一次授权码，返回绑定的映射、会话与回跳路径。
func (s Store) ConsumeGatewayCode(ctx context.Context, codeHash string, now time.Time) (mappingID, username, sessionID, returnPath string, err error) {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return "", "", "", "", err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE gateway_codes SET used_at=? WHERE code_hash=? AND used_at IS NULL AND expires_at>?", now.UnixNano(), codeHash, now.UnixNano())
	if err != nil {
		return "", "", "", "", err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return "", "", "", "", err
	}
	if n != 1 {
		return "", "", "", "", ErrInvalidSetupToken
	}
	if err = tx.QueryRowContext(ctx, "SELECT mapping_id,username,session_id,return_path FROM gateway_codes WHERE code_hash=?", codeHash).Scan(&mappingID, &username, &sessionID, &returnPath); err != nil {
		return "", "", "", "", err
	}
	return mappingID, username, sessionID, returnPath, tx.Commit()
}

// --- 审计、连接历史与流量 ---

func (s Store) InsertAudit(ctx context.Context, a model.AuditLog) error {
	_, err := s.DB.ExecContext(ctx, "INSERT INTO audit_logs(at,actor,action,target_type,target_id,outcome,ip,detail) VALUES(?,?,?,?,?,?,?,?)",
		a.At.UnixNano(), a.Actor, a.Action, a.TargetType, a.TargetID, a.Outcome, a.IP, a.Detail)
	return err
}

type AuditFilter struct {
	Actor, Action, TargetType string
	Since, Until              time.Time
	Limit, Offset             int
}

func (s Store) AuditLogs(ctx context.Context, f AuditFilter) ([]model.AuditLog, int, error) {
	where := " WHERE 1=1"
	args := []any{}
	if f.Actor != "" {
		where += " AND actor=?"
		args = append(args, f.Actor)
	}
	if f.Action != "" {
		where += " AND action=?"
		args = append(args, f.Action)
	}
	if f.TargetType != "" {
		where += " AND target_type=?"
		args = append(args, f.TargetType)
	}
	if !f.Since.IsZero() {
		where += " AND at>=?"
		args = append(args, f.Since.UnixNano())
	}
	if !f.Until.IsZero() {
		where += " AND at<=?"
		args = append(args, f.Until.UnixNano())
	}
	var total int
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM audit_logs"+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if f.Offset < 0 {
		f.Offset = 0
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT id,at,actor,action,target_type,target_id,outcome,ip,detail FROM audit_logs"+where+" ORDER BY at DESC,id DESC LIMIT ? OFFSET ?", append(args, limit, f.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []model.AuditLog{}
	for rows.Next() {
		var a model.AuditLog
		var at int64
		if err = rows.Scan(&a.ID, &at, &a.Actor, &a.Action, &a.TargetType, &a.TargetID, &a.Outcome, &a.IP, &a.Detail); err != nil {
			return nil, 0, err
		}
		a.At = time.Unix(0, at).UTC()
		out = append(out, a)
	}
	return out, total, rows.Err()
}

func (s Store) InsertConnectionHistory(ctx context.Context, h model.ConnectionHistory) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO connection_history(id,username,remote_addr,started_at,ended_at,reason,bindings,bytes_in,bytes_out)
 VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO NOTHING`, h.ID, h.Username, h.RemoteAddr, h.StartedAt.UnixNano(), h.EndedAt.UnixNano(), h.Reason, h.Bindings, h.BytesIn, h.BytesOut)
	return err
}

func (s Store) ConnectionHistory(ctx context.Context, username string, limit, offset int) ([]model.ConnectionHistory, int, error) {
	where := " WHERE 1=1"
	args := []any{}
	if username != "" {
		where += " AND username=?"
		args = append(args, username)
	}
	var total int
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM connection_history"+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT id,username,remote_addr,started_at,ended_at,reason,bindings,bytes_in,bytes_out FROM connection_history"+where+" ORDER BY ended_at DESC LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []model.ConnectionHistory{}
	for rows.Next() {
		var h model.ConnectionHistory
		var started, ended int64
		if err = rows.Scan(&h.ID, &h.Username, &h.RemoteAddr, &started, &ended, &h.Reason, &h.Bindings, &h.BytesIn, &h.BytesOut); err != nil {
			return nil, 0, err
		}
		h.StartedAt, h.EndedAt = time.Unix(0, started).UTC(), time.Unix(0, ended).UTC()
		out = append(out, h)
	}
	return out, total, rows.Err()
}

func (s Store) UpsertTraffic(ctx context.Context, day, username, mappingID string, bytesIn, bytesOut int64) error {
	if bytesIn == 0 && bytesOut == 0 {
		return nil
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO traffic_daily(day,username,mapping_id,bytes_in,bytes_out) VALUES(?,?,?,?,?)
 ON CONFLICT(day,username,mapping_id) DO UPDATE SET bytes_in=bytes_in+excluded.bytes_in, bytes_out=bytes_out+excluded.bytes_out`,
		day, username, mappingID, bytesIn, bytesOut)
	return err
}

// TrafficTop 返回自 fromDay（含）以来按用户聚合的流量，用于概览 Top 用户。
func (s Store) TrafficTop(ctx context.Context, fromDay string, limit int) ([]model.TrafficDaily, error) {
	if limit <= 0 || limit > 100 {
		limit = 10
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT username, '' AS mapping_id, SUM(bytes_in) AS bytes_in, SUM(bytes_out) AS bytes_out
 FROM traffic_daily WHERE day>=? GROUP BY username ORDER BY (SUM(bytes_in)+SUM(bytes_out)) DESC LIMIT ?`, fromDay, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.TrafficDaily{}
	for rows.Next() {
		var t model.TrafficDaily
		if err = rows.Scan(&t.Username, &t.MappingID, &t.BytesIn, &t.BytesOut); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// CleanupRetention 删除超过保留期的审计、连接历史与流量汇总。
func (s Store) CleanupRetention(ctx context.Context, auditBefore, connBefore, trafficBefore time.Time) error {
	if _, err := s.DB.ExecContext(ctx, "DELETE FROM audit_logs WHERE at<?", auditBefore.UnixNano()); err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, "DELETE FROM connection_history WHERE ended_at<?", connBefore.UnixNano()); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, "DELETE FROM traffic_daily WHERE day<?", trafficBefore.Format("2006-01-02"))
	return err
}

// --- 远程目标主机指纹 ---

func (s Store) KnownHost(ctx context.Context, username, mappingID string) (model.SSHKnownHost, error) {
	var h model.SSHKnownHost
	var confirmed int64
	err := s.DB.QueryRowContext(ctx, `SELECT username,mapping_id,target_host,target_port,key_type,fingerprint,public_key,confirmed_at
 FROM ssh_known_hosts WHERE username=? AND mapping_id=?`, username, mappingID).
		Scan(&h.Username, &h.MappingID, &h.TargetHost, &h.TargetPort, &h.KeyType, &h.Fingerprint, &h.PublicKey, &confirmed)
	if err != nil {
		return h, err
	}
	h.ConfirmedAt = time.Unix(0, confirmed).UTC()
	return h, nil
}

func (s Store) SaveKnownHost(ctx context.Context, h model.SSHKnownHost) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO ssh_known_hosts(username,mapping_id,target_host,target_port,key_type,fingerprint,public_key,confirmed_at)
 VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(username,mapping_id) DO UPDATE SET
 target_host=excluded.target_host, target_port=excluded.target_port, key_type=excluded.key_type,
 fingerprint=excluded.fingerprint, public_key=excluded.public_key, confirmed_at=excluded.confirmed_at`,
		h.Username, h.MappingID, h.TargetHost, h.TargetPort, h.KeyType, h.Fingerprint, h.PublicKey, h.ConfirmedAt.UnixNano())
	return err
}

// --- RDP 目标证书 ---

func (s Store) RDPKnownCert(ctx context.Context, username, mappingID string) (model.RDPKnownCert, error) {
	var c model.RDPKnownCert
	var notAfter, confirmed int64
	err := s.DB.QueryRowContext(ctx, `SELECT username,mapping_id,fingerprint,subject,issuer,not_after,confirmed_at
 FROM rdp_known_certs WHERE username=? AND mapping_id=?`, username, mappingID).
		Scan(&c.Username, &c.MappingID, &c.Fingerprint, &c.Subject, &c.Issuer, &notAfter, &confirmed)
	if err != nil {
		return c, err
	}
	c.NotAfter = time.Unix(0, notAfter).UTC()
	c.ConfirmedAt = time.Unix(0, confirmed).UTC()
	return c, nil
}

func (s Store) SaveRDPKnownCert(ctx context.Context, c model.RDPKnownCert) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO rdp_known_certs(username,mapping_id,fingerprint,subject,issuer,not_after,confirmed_at)
 VALUES(?,?,?,?,?,?,?) ON CONFLICT(username,mapping_id) DO UPDATE SET
 fingerprint=excluded.fingerprint, subject=excluded.subject, issuer=excluded.issuer,
 not_after=excluded.not_after, confirmed_at=excluded.confirmed_at`,
		c.Username, c.MappingID, c.Fingerprint, c.Subject, c.Issuer, c.NotAfter.UnixNano(), c.ConfirmedAt.UnixNano())
	return err
}

// --- 后台上传 TLS 证书 ---

func (s Store) CreateTLSCertificate(ctx context.Context, c model.TLSCertificate) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO tls_certificates(id,name,cert_pem,key_cipher,key_version,not_after,created_at)
 VALUES(?,?,?,?,?,?,?)`, c.ID, c.Name, c.CertPEM, c.KeyCipher, c.KeyVersion, c.NotAfter.UnixNano(), c.CreatedAt.UnixNano())
	return err
}

func (s Store) TLSCertificates(ctx context.Context) ([]model.TLSCertificate, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,name,cert_pem,key_cipher,key_version,not_after,created_at FROM tls_certificates ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []model.TLSCertificate{}
	for rows.Next() {
		var c model.TLSCertificate
		var notAfter, created int64
		if err := rows.Scan(&c.ID, &c.Name, &c.CertPEM, &c.KeyCipher, &c.KeyVersion, &notAfter, &created); err != nil {
			return nil, err
		}
		c.NotAfter = time.Unix(0, notAfter).UTC()
		c.CreatedAt = time.Unix(0, created).UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s Store) TLSCertificate(ctx context.Context, id string) (model.TLSCertificate, error) {
	var c model.TLSCertificate
	var notAfter, created int64
	err := s.DB.QueryRowContext(ctx, `SELECT id,name,cert_pem,key_cipher,key_version,not_after,created_at FROM tls_certificates WHERE id=?`, id).
		Scan(&c.ID, &c.Name, &c.CertPEM, &c.KeyCipher, &c.KeyVersion, &notAfter, &created)
	if err != nil {
		return c, err
	}
	c.NotAfter = time.Unix(0, notAfter).UTC()
	c.CreatedAt = time.Unix(0, created).UTC()
	return c, nil
}

func (s Store) DeleteTLSCertificate(ctx context.Context, id string) error {
	result, err := s.DB.ExecContext(ctx, "DELETE FROM tls_certificates WHERE id=?", id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
}

func (s Store) TLSCertificateByName(ctx context.Context, name string) (model.TLSCertificate, error) {
	var c model.TLSCertificate
	var notAfter, created int64
	err := s.DB.QueryRowContext(ctx, `SELECT id,name,cert_pem,key_cipher,key_version,not_after,created_at FROM tls_certificates WHERE name=?`, name).
		Scan(&c.ID, &c.Name, &c.CertPEM, &c.KeyCipher, &c.KeyVersion, &notAfter, &created)
	if err != nil {
		return c, err
	}
	c.NotAfter = time.Unix(0, notAfter).UTC()
	c.CreatedAt = time.Unix(0, created).UTC()
	return c, nil
}

func (s Store) UpdateTLSCertificate(ctx context.Context, c model.TLSCertificate) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE tls_certificates SET cert_pem=?,key_cipher=?,key_version=?,not_after=? WHERE id=?`,
		c.CertPEM, c.KeyCipher, c.KeyVersion, c.NotAfter.UnixNano(), c.ID)
	return err
}
