#!/usr/bin/env bash
# 发布包检查：内嵌资源、gzip、单 Web 端口、无开发代理、dist 不入库。
set -euo pipefail
cd "$(dirname "$0")/.."

test -x bin/puretun || { echo "缺少 bin/puretun，请先 make build" >&2; exit 1; }
test -f internal/web/dist/index.html || { echo "缺少前端构建" >&2; exit 1; }
test -f internal/web/dist/assets-manifest.json || { echo "缺少资源清单" >&2; exit 1; }
test -f internal/web/dist/vendor/rdp/iron-remote-desktop-rdp.js || { echo "缺少 IronRDP 资源" >&2; exit 1; }
test -f internal/web/dist/licenses/qrcode-generator-LICENSE.txt || { echo "缺少二维码库许可" >&2; exit 1; }
test -f internal/web/dist/vendor/novnc/vnc.html || { echo "缺少 noVNC 原生控制界面" >&2; exit 1; }
test -f internal/web/dist/vendor/novnc/vnc_lite.html || { echo "缺少 noVNC lite 界面" >&2; exit 1; }
python3 - <<'PY'
import json
import os
m = json.load(open("internal/web/dist/assets-manifest.json"))
assert m.get("targets", {}).get("ghostty"), "清单缺少 ghostty 目标"
assert m.get("targets", {}).get("novnc"), "清单缺少 noVNC 目标"
assert m.get("targets", {}).get("rdp"), "清单缺少 IronRDP 目标"
missing = [p for p, v in m["assets"].items() if not v.get("sha256") or not v.get("gzip_bytes")]
assert not missing, f"清单缺少摘要/压缩信息: {missing[:3]}"
sw = open("internal/web/dist/sw.js", encoding="utf-8").read()
assert "__PURETUN_BUILD__" not in sw, "Service Worker 未注入构建版本"
assert "puretun-shell-" in sw and "puretun-assets-" in sw, "Service Worker 缓存名异常"
assert '"/manifest.webmanifest"' not in sw, "Service Worker 不应缓存动态 manifest"
manifest = json.load(open("internal/web/dist/manifest.webmanifest", encoding="utf-8"))
icons = {i["sizes"] for i in manifest.get("icons", [])}
assert {"192x192", "512x512"} <= icons, f"PWA 图标缺失: {icons}"
for icon in manifest.get("icons", []):
    icon_path = icon["src"].lstrip("/")
    assert os.path.exists(os.path.join("internal/web/dist", icon_path)), f"PWA 图标文件缺失: {icon_path}"
assert "tabbed" in manifest.get("display_override", []), "PWA 未启用多标签模式"
tab_strip = manifest.get("tab_strip", {})
assert tab_strip.get("home_tab", {}).get("scope_patterns"), "PWA home tab 未配置"
assert tab_strip.get("new_tab_button", {}).get("url"), "PWA new tab button 未配置"
index = open("internal/web/dist/index.html", encoding="utf-8").read()
assert 'rel="manifest"' in index and "serviceWorker" not in index, "PWA 入口标记异常"
PY
if git check-ignore -q internal/web/dist/index.html; then :; else echo "internal/web/dist 必须被忽略，发布物由构建生成" >&2; exit 1; fi
if grep -R --line-number -- '--web-dev' Dockerfile compose.yaml deploy >/tmp/release-dev-flags.txt 2>/dev/null; then
  echo "生产构建不应包含 --web-dev：" >&2; cat /tmp/release-dev-flags.txt >&2; exit 1
fi

tmp="$(mktemp -d)"
cleanup() { if [ -n "${pid:-}" ]; then kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; fi; rm -rf "$tmp"; }
trap cleanup EXIT

APP_SECRET_KEY="$(bin/puretun generate-key)" \
PURETUN_LISTEN_SSH=127.0.0.1:39202 \
PURETUN_LISTEN_HTTP=127.0.0.1:39201 \
PURETUN_LISTEN_HTTPS='' \
PURETUN_LISTEN_ADMIN_SOCKET="$tmp/admin.sock" \
PURETUN_DATABASE_PATH="$tmp/state.db" \
PURETUN_HOST_KEY="$tmp/host.pem" \
PURETUN_DOMAIN_ROOT=test.localhost \
bin/puretun serve >"$tmp/server.log" 2>&1 &
pid=$!
for _ in $(seq 1 50); do
  if curl -fsS -H 'Accept: text/html' http://test.localhost:39201/ >/dev/null 2>&1; then break; fi
  sleep 0.1
done
curl -fsS -H 'Accept: text/html' http://test.localhost:39201/ | grep -q 'PureTun'
headers="$(curl -fsS -D - -o /dev/null -H 'Accept-Encoding: gzip' -H 'Accept: text/html' http://test.localhost:39201/)"
echo "$headers" | grep -qi '^content-encoding: gzip'
echo "$headers" | grep -qi '^vary: accept-encoding'
curl -fsS -H 'Accept: text/html' http://test.localhost:39201/assets-manifest.json >/dev/null
echo "release-check: 内嵌资源、gzip、单端口与无开发代理检查通过"
