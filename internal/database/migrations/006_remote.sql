-- M14：浏览器远程访问的目标主机指纹。

CREATE TABLE ssh_known_hosts (
  username TEXT NOT NULL,
  mapping_id TEXT NOT NULL REFERENCES mappings(id) ON DELETE CASCADE ON UPDATE CASCADE,
  target_host TEXT NOT NULL,
  target_port INTEGER NOT NULL,
  key_type TEXT NOT NULL,
  fingerprint TEXT NOT NULL,
  public_key TEXT NOT NULL,
  confirmed_at INTEGER NOT NULL,
  PRIMARY KEY(username, mapping_id)
) STRICT;
