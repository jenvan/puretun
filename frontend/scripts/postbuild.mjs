// 构建后处理：预压缩、第三方许可与资源清单（版本/摘要）。
import { createHash } from "node:crypto"
import { gzipSync } from "node:zlib"
import { mkdir, readFile, readdir, writeFile, copyFile, cp } from "node:fs/promises"
import path from "node:path"

const dist = path.resolve("..", "internal", "web", "dist")
const licenses = path.join(dist, "licenses")

async function walk(dir) {
  const out = []
  for (const entry of await readdir(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) out.push(...(await walk(full)))
    else out.push(full)
  }
  return out
}

// noVNC 按模块同源加载（不参与 Vite 打包），保持其相对导入结构。
await mkdir(path.join(dist, "vendor", "novnc"), { recursive: true })
await cp(path.resolve("node_modules", "@novnc", "novnc", "core"), path.join(dist, "vendor", "novnc", "core"), { recursive: true })
await cp(path.resolve("node_modules", "@novnc", "novnc", "vendor"), path.join(dist, "vendor", "novnc", "vendor"), { recursive: true })
// noVNC 原生控制界面（vnc.html / vnc_lite.html）及其 app 依赖，按同源静态页提供。
await cp(path.resolve("vendor", "novnc", "app"), path.join(dist, "vendor", "novnc", "app"), { recursive: true })
await copyFile(path.resolve("vendor", "novnc", "vnc.html"), path.join(dist, "vendor", "novnc", "vnc.html"))
await copyFile(path.resolve("vendor", "novnc", "vnc_lite.html"), path.join(dist, "vendor", "novnc", "vnc_lite.html"))

// IronRDP 为自包含 ESM（wasm base64 内联），按路由加载，不参与 Vite 打包。
await mkdir(path.join(dist, "vendor", "rdp"), { recursive: true })
await copyFile(path.resolve("node_modules", "@devolutions", "iron-remote-desktop", "iron-remote-desktop.js"), path.join(dist, "vendor", "rdp", "iron-remote-desktop.js"))
await copyFile(path.resolve("node_modules", "@devolutions", "iron-remote-desktop-rdp", "iron-remote-desktop-rdp.js"), path.join(dist, "vendor", "rdp", "iron-remote-desktop-rdp.js"))

// 用构建内容派生 SW 缓存版本，升级后自动清理旧壳与旧资源。
const swPath = path.join(dist, "sw.js")
const sw = await readFile(swPath, "utf8")
const buildID = createHash("sha256").update(await readFile(path.join(dist, "index.html"))).update(sw).digest("hex").slice(0, 12)
await writeFile(swPath, sw.replace("__PURETUN_BUILD__", buildID))

const files = await walk(dist)
const manifest = { generated_at: new Date().toISOString(), assets: {}, targets: {} }
for (const file of files) {
  if (file.endsWith(".gz") || file.includes(`${path.sep}licenses${path.sep}`) || file.endsWith("assets-manifest.json")) continue
  const rel = path.relative(dist, file).split(path.sep).join("/")
  const raw = await readFile(file)
  const gz = gzipSync(raw, { level: 9 })
  await writeFile(`${file}.gz`, gz)
  const sha256 = createHash("sha256").update(raw).digest("hex")
  manifest.assets[rel] = { bytes: raw.length, gzip_bytes: gz.length, sha256, gzip_sha256: createHash("sha256").update(gz).digest("hex") }
  if (rel.includes("ghostty-web")) manifest.targets.ghostty = { version: "0.4.0", path: rel, sha256 }
  if (rel === "vendor/novnc/core/rfb.js") manifest.targets.novnc = { version: "1.7.0", path: rel, sha256 }
  if (rel === "vendor/rdp/iron-remote-desktop-rdp.js") manifest.targets.rdp = { version: "0.7.0", path: rel, sha256 }
}

await mkdir(licenses, { recursive: true })
await copyFile(path.resolve("node_modules", "ghostty-web", "LICENSE"), path.join(licenses, "ghostty-web-LICENSE.txt"))
await copyFile(path.resolve("node_modules", "@novnc", "novnc", "LICENSE.txt"), path.join(licenses, "novnc-LICENSE.txt"))
await copyFile(path.resolve("node_modules", "@novnc", "novnc", "AUTHORS"), path.join(licenses, "novnc-AUTHORS.txt"))
await writeFile(path.join(licenses, "ironrdp-NOTICE.txt"), [
  "IronRDP browser packages",
  "@devolutions/iron-remote-desktop 0.11.0 — MIT OR Apache-2.0",
  "@devolutions/iron-remote-desktop-rdp 0.7.0 — MIT OR Apache-2.0",
  "Source: https://github.com/Devolutions/IronRDP",
  "Distributed as self-contained ESM with inlined WASM; no modifications.",
  "",
].join("\n"))
await writeFile(path.join(licenses, "qrcode-generator-LICENSE.txt"), [
  "QR Code Generator for JavaScript",
  "Copyright (c) 2009 Kazuhiko Arase",
  "Package: qrcode-generator 1.4.4",
  "Source: https://github.com/kazuhikoarase/qrcode-generator",
  "",
  "Licensed under the MIT License: http://www.opensource.org/licenses/mit-license.php",
  "",
  "Permission is hereby granted, free of charge, to any person obtaining a copy",
  "of this software and associated documentation files (the \"Software\"), to deal",
  "in the Software without restriction, including without limitation the rights",
  "to use, copy, modify, merge, publish, distribute, sublicense, and/or sell",
  "copies of the Software, and to permit persons to whom the Software is",
  "furnished to do so, subject to the following conditions:",
  "",
  "The above copyright notice and this permission notice shall be included in",
  "all copies or substantial portions of the Software.",
  "",
  "THE SOFTWARE IS PROVIDED \"AS IS\", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR",
  "IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,",
  "FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE",
  "AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER",
  "LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,",
  "OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN",
  "THE SOFTWARE.",
  "",
].join("\n"))
await writeFile(path.join(dist, "assets-manifest.json"), JSON.stringify(manifest, null, 2))
console.log(`postbuild: ${Object.keys(manifest.assets).length} assets gzip + licenses + manifest`)
