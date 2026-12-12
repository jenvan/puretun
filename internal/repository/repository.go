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

var ErrConflict = errors.New("版本冲突，请刷新后重试")

type Store struct{ DB *sql.DB }
type rowScanner interface{ Scan(...any) error }

const userColumns = "account,password_hash,role,enabled,duration_ns,fixed_subdomain,allowed_ports,expiry_ns,note,created_at"

func scanUser(s rowScanner) (model.User, error) {
	var u model.User
	var enabled bool
	var ports string
	var created int64
	if err := s.Scan(&u.Account, &u.PasswordHash, &u.Role, &enabled, &u.Duration, &u.FixedSubdomain, &ports, &u.Expiry, &u.Note, &created); err != nil {
		return u, err
	}
	u.Enabled = &enabled
	u.CreatedAt = time.Unix(0, created).UTC()
	return u, json.Unmarshal([]byte(ports), &u.AllowedPorts)
}

func (s Store) User(ctx context.Context, name string) (model.User, error) {
	return scanUser(s.DB.QueryRowContext(ctx, "SELECT "+userColumns+" FROM users WHERE account=?", name))
}
func (s Store) Users(ctx context.Context) ([]model.User, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+userColumns+" FROM users ORDER BY account")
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
func (s Store) PutUser(ctx context.Context, u model.User) error {
	ports := u.AllowedPorts
	if ports == nil {
		ports = []int{}
	}
	jsonPorts, err := json.Marshal(ports)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO users (`+userColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?)
 ON CONFLICT(account) DO UPDATE SET password_hash=excluded.password_hash, enabled=excluded.enabled,
 duration_ns=excluded.duration_ns, fixed_subdomain=excluded.fixed_subdomain, allowed_ports=excluded.allowed_ports,
 expiry_ns=excluded.expiry_ns, note=excluded.note, created_at=excluded.created_at`, u.Account, u.PasswordHash, u.Role, u.IsEnabled(), u.Duration, u.FixedSubdomain, string(jsonPorts), u.Expiry, u.Note, u.CreatedAt.UnixNano())
	return err
}
func (s Store) DeleteUser(ctx context.Context, name string) error {
	result, err := s.DB.ExecContext(ctx, "DELETE FROM users WHERE account=?", name)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return sql.ErrNoRows
	}
	return err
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
