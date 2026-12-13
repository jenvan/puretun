-- M17：用户 HTTP 授权、子域前缀与后台上传证书。

ALTER TABLE users ADD COLUMN allow_http INTEGER CHECK(allow_http IS NULL OR allow_http IN (0, 1));
ALTER TABLE users ADD COLUMN subdomain_prefix TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX users_subdomain_prefix_unique ON users(subdomain_prefix) WHERE subdomain_prefix <> '';

CREATE TABLE tls_certificates (
  id TEXT PRIMARY KEY NOT NULL,
  name TEXT NOT NULL UNIQUE,
  cert_pem BLOB NOT NULL,
  key_cipher BLOB NOT NULL,
  key_version INTEGER NOT NULL CHECK(key_version >= 0),
  not_after INTEGER NOT NULL,
  created_at INTEGER NOT NULL
) STRICT;
