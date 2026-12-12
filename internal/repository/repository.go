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

const userColumns = "username,password_hash,role,enabled,duration_ns,allowed_ports,expiry_ns,note,created_at,max_connections,max_mappings,allow_tcp"

func scanUser(s rowScanner) (model.User, error) {
	var u model.User
	var enabled bool
	var ports string
	var created int64
	var maxConns, maxMaps, allowTCP sql.NullInt64
	if err := s.Scan(&u.Username, &u.PasswordHash, &u.Role, &enabled, &u.Duration, &ports, &u.Expiry, &u.Note, &created, &maxConns, &maxMaps, &allowTCP); err != nil {
		return u, err
	}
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
	_, err = s.DB.ExecContext(ctx, `INSERT INTO users (`+userColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(username) DO UPDATE SET password_hash=excluded.password_hash, role=excluded.role, enabled=excluded.enabled,
 duration_ns=excluded.duration_ns, allowed_ports=excluded.allowed_ports, expiry_ns=excluded.expiry_ns, note=excluded.note,
 created_at=excluded.created_at, max_connections=excluded.max_connections, max_mappings=excluded.max_mappings,
 allow_tcp=excluded.allow_tcp`,
		u.Username, u.PasswordHash, u.Role, u.IsEnabled(), u.Duration, string(jsonPorts), u.Expiry, u.Note, u.CreatedAt.UnixNano(),
		nullableInt(u.MaxConnections), nullableInt(u.MaxMappings), nullableBool(u.AllowTCP))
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

const mappingColumns = "id,username,name,group_name,protocol,target_host,target_port,enabled,anonymous,subdomain,tcp_mode,tcp_port,revision,created_at,updated_at"

func scanMapping(s rowScanner) (model.Mapping, error) {
	var m model.Mapping
	var sub sql.NullString
	var port sql.NullInt64
	var created, updated int64
	if err := s.Scan(&m.ID, &m.Username, &m.Name, &m.Group, &m.Protocol, &m.TargetHost, &m.TargetPort,
		&m.Enabled, &m.Anonymous, &sub, &m.TCPMode, &port, &m.Revision, &created, &updated); err != nil {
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
	_, err = tx.ExecContext(ctx, "INSERT INTO mappings("+mappingColumns+") VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)",
		m.ID, m.Username, m.Name, m.Group, m.Protocol, m.TargetHost, m.TargetPort, m.Enabled, m.Anonymous,
		nullText(m.Subdomain), m.TCPMode, nullableInt(m.TCPPort), m.Revision, m.CreatedAt.UnixNano(), m.UpdatedAt.UnixNano())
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
 enabled=?, anonymous=?, subdomain=?, tcp_mode=?, tcp_port=?, revision=revision+1, updated_at=? WHERE id=? AND revision=?`,
		m.Name, m.Group, m.Protocol, m.TargetHost, m.TargetPort, m.Enabled, m.Anonymous, nullText(m.Subdomain),
		m.TCPMode, nullableInt(m.TCPPort), m.UpdatedAt.UnixNano(), m.ID, expected)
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
