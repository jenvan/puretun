# 远程访问前端资源评估

**2026-12-12 实现并实测 M14；M16 原型已加入 IronRDP 并复测。** 标准发行包采用构建时预压缩、Go 内嵌、浏览器按协议懒加载。M14 提供 SSH（ghostty-web 0.4.0）和 VNC（noVNC 1.7.0）；M16 原型加入 IronRDP（0.11.0 + 0.7.0）。默认不需要独立资源站，`assets_base_url` 仅用于可选的 ghostty-web 单文件镜像。

## 实测结果（M14 构建）

环境：Node 26 / pnpm 10 / Vite 6 / 本机 macOS arm64。数据取自 `make web-build` 的 `internal/web/dist/assets-manifest.json`（每个文件 `gzip -9` 后求和，1 KiB = 1024 B）。

| 资源 | 文件数 | 原始字节 | gzip 字节 | gzip 约值 |
|---|---:|---:|---:|---:|
| ghostty-web 0.4.0（含内联 WASM，按路由分包） | 1 | 638,368 | 184,414 | 180 KiB |
| noVNC 1.7.0（core/vendor + 原生 vnc.html/app 控制界面） | 124 | 1,308,696 | 328,352 | 321 KiB |
| IronRDP `iron-remote-desktop` 0.11.0 | 1 | 128,765 | 35,277 | 34 KiB |
| IronRDP `iron-remote-desktop-rdp` 0.7.0（WASM 内联） | 1 | 6,090,277 | 2,238,900 | 2.14 MiB |
| IronRDP 合计 | 2 | 6,219,042 | 2,274,177 | 2.17 MiB |
| PureTun 应用、页面、样式、许可与清单 | — | 253,170 | 96,482 | 94 KiB |
| **dist 合计（不含 `.gz` 副本）** | **151** | **8,419,276** | **2,883,424** | **2.75 MiB** |

- 可执行文件 `bin/puretun`：31,453,666 B（约 30.0 MiB），内含上述原始资源及每文件 `.gz` 副本；相较 M14 的 21,837,778 B 增加约 9.62 MB（IronRDP/noVNC 原生 UI 原始 + gzip + 元数据）。体积主体仍为 Go 运行时、SQLite 与远程资源。
- RDP 资源只由 `/rdp/<id>` 路由动态加载；SSH/VNC 首屏不会下载 IronRDP。
- 浏览器实测（本机、已登录、连接目标后）：SSH 页面 load 15 ms、JS heap 27 MB；VNC 页面 load 14 ms、JS heap 33 MB。为单次本机采样，未做网络限速、冷缓存或多次统计，正式基准在 M15 复测。
- 浏览器实测 RDP 页面：证书探测/首屏 load 179 ms（冷）、刷新后约 26 ms；未连接时 JS heap 约 21 MB，连接真实 Windows 桌面后约 40 MB；IronRDP 只在点击连接后加载（首次下载约 6.2 MB 原始/2.27 MB gzip，第二次命中缓存）。未进入真实 NLA，因此不含 RDP 桌面渲染的启动/内存数据。
- 许可证与来源：`dist/licenses/ghostty-web-LICENSE.txt`（MIT）、`novnc-LICENSE.txt`（MPL-2.0）、`novnc-AUTHORS.txt`、`ironrdp-NOTICE.txt`（MIT OR Apache-2.0）；`dist/assets-manifest.json` 记录每个资源的逻辑路径、原始/压缩长度、SHA-256 与目标版本。
- 未包含：SQLite 数据、HTTP 头、Go 代码、嵌入元数据；RDP 资源在 M16 单独测量并追加。

### 复测口径

1. 以 `frontend/pnpm-lock.yaml` 锁定的 `ghostty-web@0.4.0` 与 `@novnc/novnc@1.7.0` 为唯一输入，不依赖本地 xtun 目录或线上站点。
2. 构建后由 `frontend/scripts/postbuild.mjs` 遍历 `dist`，逐文件 `zlib.gzipSync(level: 9)` 生成 `.gz`，复制第三方许可并生成清单；表中 gzip 为各文件压缩后长度之和。
3. ghostty-web 的 WASM 由发布 JS 内联（base64），浏览器加载一次即可，无额外 `.wasm` 请求；noVNC 以 `dist/vendor/novnc/` 同源模块树提供，不参与 Vite 打包。
4. 浏览器数据来自 Chrome + agent-browser 的 `performance` 与 `performance.memory` 单次采样；heap 含页面框架与远程客户端，不代表服务端内存。
5. IronRDP 0.11.0/0.7.0 的实测值为 `@devolutions/iron-remote-desktop` 与 `-rdp` 发布 ESM（RDP 包 WASM 已 base64 内联），由 postbuild 同源复制到 `dist/vendor/rdp/`。其许可为 MIT OR Apache-2.0，`dist/licenses/ironrdp-NOTICE.txt` 记录版本与源码地址。RDP 启动/内存尚未在真实 Windows NLA 目标上实测。

## 交付要求

- 构建以锁定的发布依赖和完整性摘要为输入。保留第三方声明、许可及源码获取方式，特别核对 noVNC 的 MPL-2.0 和所含依赖。构建产物不入库，仅由 `make web-build` 生成后嵌入。
- 登录、面板、管理、远程页面外壳和加载器始终本地提供。远程库按路由独立分包（`SshView` / `VncView` 动态导入），不做全局预载或 PWA 预缓存；noVNC 只在 VNC 路由加载。
- 内嵌清单记录逻辑路径、内容指纹、原始长度和编码。支持 gzip 的请求发送 `.gz` 并返回 `Content-Encoding: gzip`、`Vary: Accept-Encoding` 与区分表示的 ETag；不支持时发送原始文件。带哈希的静态资源长期缓存，`index.html` 与清单 `no-cache`。缺失 `.gz` 回退原始文件。
- `assets_base_url` 为空时全程同源。设置后仅对 ghostty-web 单文件启用镜像：本地清单锁定版本与 SHA-256，镜像提供 `puretun-assets.json`（`assets.ghostty.version/path/sha256`），浏览器校验摘要一致且文件字节 SHA-256 匹配后才以 blob 导入；超时、版本不符、摘要不符或 CORS 失败均回退内嵌副本。镜像不得自报摘要覆盖本地值，跨源请求不携带凭据。
- noVNC 由 56 个模块组成，无法逐项用浏览器 SRI 保证完整性，按规则保留同源加载；若需要镜像，必须整树同版本并由部署方保证静态内容一致，不启用浏览器动态校验。
- 镜像不承载 HTML、API、认证、目标凭据或 WebSocket。镜像与内嵌资源均不改变 TAD §7.1 的静态来源选择。发布时按[编码计划](CODING_PLAN.md)复测并更新本表。
