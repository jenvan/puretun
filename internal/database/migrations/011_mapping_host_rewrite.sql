-- M18：HTTP 映射可选将上游 Host 改写为声明目标地址。

ALTER TABLE mappings ADD COLUMN rewrite_host INTEGER NOT NULL DEFAULT 0
  CHECK(rewrite_host IN (0, 1));
