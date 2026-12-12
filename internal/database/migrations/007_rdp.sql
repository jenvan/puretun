-- M16：浏览器 RDP 的目标 TLS 证书确认记录。

CREATE TABLE rdp_known_certs (
  username TEXT NOT NULL,
  mapping_id TEXT NOT NULL REFERENCES mappings(id) ON DELETE CASCADE ON UPDATE CASCADE,
  fingerprint TEXT NOT NULL,
  subject TEXT NOT NULL,
  issuer TEXT NOT NULL,
  not_after INTEGER NOT NULL,
  confirmed_at INTEGER NOT NULL,
  PRIMARY KEY(username, mapping_id)
) STRICT;
