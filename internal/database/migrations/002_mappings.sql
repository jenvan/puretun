-- M10：用户配额与公钥、持久映射。开发阶段直接替换旧字段，不保留账号固定子域。

ALTER TABLE users RENAME COLUMN account TO username;
ALTER TABLE users DROP COLUMN fixed_subdomain;
ALTER TABLE users ADD COLUMN max_connections INTEGER CHECK(max_connections IS NULL OR max_connections BETWEEN 1 AND 4096);
ALTER TABLE users ADD COLUMN max_mappings INTEGER CHECK(max_mappings IS NULL OR max_mappings BETWEEN 1 AND 4096);
ALTER TABLE users ADD COLUMN allow_tcp INTEGER CHECK(allow_tcp IS NULL OR allow_tcp IN (0, 1));

CREATE TABLE ssh_keys (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  username TEXT NOT NULL REFERENCES users(username) ON DELETE CASCADE ON UPDATE CASCADE,
  name TEXT NOT NULL,
  algorithm TEXT NOT NULL,
  public_key TEXT NOT NULL,
  fingerprint TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0, 1)),
  created_at INTEGER NOT NULL,
  UNIQUE(username, name),
  UNIQUE(fingerprint)
) STRICT;

CREATE TABLE mappings (
  id TEXT PRIMARY KEY NOT NULL,
  username TEXT NOT NULL REFERENCES users(username) ON DELETE CASCADE ON UPDATE CASCADE,
  name TEXT NOT NULL,
  group_name TEXT NOT NULL DEFAULT '',
  protocol TEXT NOT NULL CHECK(protocol IN ('http', 'tcp', 'ssh', 'vnc', 'rdp')),
  target_host TEXT NOT NULL DEFAULT '',
  target_port INTEGER NOT NULL DEFAULT 0 CHECK(target_port BETWEEN 0 AND 65535),
  enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0, 1)),
  anonymous INTEGER NOT NULL DEFAULT 0 CHECK(anonymous IN (0, 1)),
  subdomain TEXT,
  tcp_mode TEXT NOT NULL DEFAULT 'none' CHECK(tcp_mode IN ('none', 'auto', 'fixed')),
  tcp_port INTEGER CHECK(tcp_port BETWEEN 1 AND 65535),
  revision INTEGER NOT NULL DEFAULT 1 CHECK(revision > 0),
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  UNIQUE(username, name),
  CHECK(
    (protocol = 'http' AND subdomain IS NOT NULL AND tcp_mode = 'none' AND tcp_port IS NULL)
    OR (protocol = 'tcp' AND subdomain IS NULL AND tcp_mode IN ('auto', 'fixed'))
    OR (protocol IN ('ssh', 'vnc', 'rdp') AND subdomain IS NULL)
  ),
  CHECK((tcp_mode = 'fixed') = (tcp_port IS NOT NULL)),
  CHECK(anonymous = 0 OR protocol = 'http')
) STRICT;

CREATE UNIQUE INDEX mappings_subdomain ON mappings(subdomain) WHERE subdomain IS NOT NULL;
CREATE UNIQUE INDEX mappings_tcp_port ON mappings(tcp_port) WHERE tcp_port IS NOT NULL;
CREATE INDEX mappings_username ON mappings(username);
