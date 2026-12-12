-- M13：出站代理用户授权、审计、连接历史与按日流量汇总。

ALTER TABLE users ADD COLUMN allow_egress INTEGER CHECK(allow_egress IS NULL OR allow_egress IN (0, 1));

CREATE TABLE audit_logs (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  at INTEGER NOT NULL,
  actor TEXT NOT NULL,
  action TEXT NOT NULL,
  target_type TEXT NOT NULL,
  target_id TEXT NOT NULL DEFAULT '',
  outcome TEXT NOT NULL CHECK(outcome IN ('success', 'failure')),
  ip TEXT NOT NULL DEFAULT '',
  detail TEXT NOT NULL DEFAULT '' CHECK(detail = '' OR json_valid(detail))
) STRICT;
CREATE INDEX audit_logs_at ON audit_logs(at DESC);
CREATE INDEX audit_logs_actor ON audit_logs(actor);

CREATE TABLE connection_history (
  id TEXT PRIMARY KEY NOT NULL,
  username TEXT NOT NULL,
  remote_addr TEXT NOT NULL,
  started_at INTEGER NOT NULL,
  ended_at INTEGER NOT NULL,
  reason TEXT NOT NULL,
  bindings INTEGER NOT NULL DEFAULT 0 CHECK(bindings >= 0),
  bytes_in INTEGER NOT NULL DEFAULT 0 CHECK(bytes_in >= 0),
  bytes_out INTEGER NOT NULL DEFAULT 0 CHECK(bytes_out >= 0)
) STRICT;
CREATE INDEX connection_history_username ON connection_history(username);
CREATE INDEX connection_history_ended ON connection_history(ended_at DESC);

CREATE TABLE traffic_daily (
  day TEXT NOT NULL,
  username TEXT NOT NULL,
  mapping_id TEXT NOT NULL DEFAULT '',
  bytes_in INTEGER NOT NULL DEFAULT 0 CHECK(bytes_in >= 0),
  bytes_out INTEGER NOT NULL DEFAULT 0 CHECK(bytes_out >= 0),
  PRIMARY KEY(day, username, mapping_id)
) STRICT;
CREATE INDEX traffic_daily_username ON traffic_daily(username);
