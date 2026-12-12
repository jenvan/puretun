-- M11：Web 身份、可撤销会话、TOTP 与一次性初始化令牌。

ALTER TABLE users ADD COLUMN totp_secret BLOB;
ALTER TABLE users ADD COLUMN totp_secret_version INTEGER NOT NULL DEFAULT 0 CHECK(totp_secret_version >= 0);
ALTER TABLE users ADD COLUMN totp_enabled INTEGER NOT NULL DEFAULT 0 CHECK(totp_enabled IN (0, 1));
ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0 CHECK(totp_last_step >= 0);

CREATE TABLE web_sessions (
  id TEXT PRIMARY KEY NOT NULL,
  token_hash TEXT NOT NULL UNIQUE,
  username TEXT NOT NULL REFERENCES users(username) ON DELETE CASCADE ON UPDATE CASCADE,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  last_seen_at INTEGER NOT NULL,
  reauth_at INTEGER NOT NULL DEFAULT 0,
  ip TEXT NOT NULL DEFAULT '',
  user_agent TEXT NOT NULL DEFAULT '',
  auth_level TEXT NOT NULL DEFAULT 'full' CHECK(auth_level IN ('pending_totp', 'full')),
  revoked INTEGER NOT NULL DEFAULT 0 CHECK(revoked IN (0, 1))
) STRICT;
CREATE INDEX web_sessions_username ON web_sessions(username);

CREATE TABLE totp_recovery_codes (
  code_hash TEXT PRIMARY KEY NOT NULL,
  username TEXT NOT NULL REFERENCES users(username) ON DELETE CASCADE ON UPDATE CASCADE,
  created_at INTEGER NOT NULL,
  used_at INTEGER
) STRICT;

CREATE TABLE setup_tokens (
  id INTEGER PRIMARY KEY CHECK(id = 1),
  token_hash TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  used_at INTEGER
) STRICT;
