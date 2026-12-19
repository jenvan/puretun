-- M18：TCP 映射 SSH 本地转发与映射级访问公钥。

ALTER TABLE mappings ADD COLUMN tcp_access TEXT NOT NULL DEFAULT 'direct'
  CHECK(tcp_access IN ('direct', 'ssh'));

CREATE TABLE mapping_keys (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  mapping_id TEXT NOT NULL REFERENCES mappings(id) ON DELETE CASCADE ON UPDATE CASCADE,
  name TEXT NOT NULL,
  algorithm TEXT NOT NULL,
  public_key TEXT NOT NULL,
  fingerprint TEXT NOT NULL,
  enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0, 1)),
  created_at INTEGER NOT NULL,
  UNIQUE(mapping_id, name),
  UNIQUE(fingerprint)
) STRICT;

CREATE INDEX mapping_keys_mapping ON mapping_keys(mapping_id);
