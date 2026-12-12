-- M12：私有 HTTP 网关的一次性授权码。

CREATE TABLE gateway_codes (
  code_hash TEXT PRIMARY KEY NOT NULL,
  mapping_id TEXT NOT NULL REFERENCES mappings(id) ON DELETE CASCADE,
  username TEXT NOT NULL,
  session_id TEXT NOT NULL,
  return_path TEXT NOT NULL,
  created_at INTEGER NOT NULL,
  expires_at INTEGER NOT NULL,
  used_at INTEGER
) STRICT;
CREATE INDEX gateway_codes_mapping ON gateway_codes(mapping_id);
