CREATE TABLE install_key (
  id INTEGER PRIMARY KEY CHECK(id = 1),
  verifier BLOB NOT NULL
) STRICT;
CREATE TABLE users (
  account TEXT PRIMARY KEY NOT NULL,
  password_hash TEXT NOT NULL,
  role TEXT NOT NULL DEFAULT 'user' CHECK(role IN ('admin','user')),
  enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0,1)),
  duration_ns INTEGER NOT NULL DEFAULT 0 CHECK(duration_ns >= 0),
  fixed_subdomain TEXT NOT NULL DEFAULT '',
  allowed_ports TEXT NOT NULL DEFAULT '[]' CHECK(json_valid(allowed_ports) AND json_type(allowed_ports) = 'array'),
  expiry_ns INTEGER NOT NULL DEFAULT 0 CHECK(expiry_ns >= 0),
  note TEXT NOT NULL DEFAULT '',
  created_at INTEGER NOT NULL
) STRICT;
CREATE TABLE settings (
  key TEXT PRIMARY KEY NOT NULL,
  value BLOB NOT NULL,
  key_version INTEGER NOT NULL CHECK(key_version >= 0)
) STRICT;
CREATE TABLE settings_state (
  id INTEGER PRIMARY KEY CHECK(id = 1),
  revision INTEGER NOT NULL CHECK(revision >= 0),
  applied_revision INTEGER NOT NULL CHECK(applied_revision BETWEEN 0 AND revision),
  status TEXT NOT NULL CHECK(status IN ('pending','applied','failed'))
) STRICT;
INSERT INTO settings_state VALUES(1,0,0,'pending');
