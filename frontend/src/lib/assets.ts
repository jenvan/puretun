import { state } from "./session"

interface AssetTarget {
  version: string
  path: string
  sha256: string
}
interface BuildManifest {
  targets?: { ghostty?: AssetTarget; novnc?: AssetTarget }
}

function hex(buffer: ArrayBuffer): string {
  return Array.from(new Uint8Array(buffer))
    .map((b) => b.toString(16).padStart(2, "0"))
    .join("")
}

function mirrorURL(base: string, path: string): string {
  return `${base.replace(/\/+$/, "")}/${path.replace(/^\/+/, "")}`
}

/**
 * 加载 ghostty-web：默认使用内嵌构建；配置 assets_base_url 时校验同版本镜像摘要，
 * 任何失败（网络、版本、完整性）都回退到内嵌副本。
 */
export async function loadGhostty(): Promise<typeof import("ghostty-web")> {
  const bundled = () => import("ghostty-web")
  const base = state.me?.assets_base_url
  if (!base) return bundled()
  try {
    const localResp = await fetch("/assets-manifest.json", { credentials: "same-origin" })
    if (!localResp.ok) return bundled()
    const local = (await localResp.json()) as BuildManifest
    const localTarget = local.targets?.ghostty
    if (!localTarget) return bundled()

    const mirrorResp = await fetch(mirrorURL(base, "puretun-assets.json"), {
      mode: "cors",
      credentials: "omit",
      cache: "no-cache",
    })
    if (!mirrorResp.ok) return bundled()
    const mirror = (await mirrorResp.json()) as { assets?: { ghostty?: AssetTarget } }
    const target = mirror.assets?.ghostty
    if (!target || target.version !== localTarget.version || target.sha256 !== localTarget.sha256) {
      return bundled()
    }
    const resp = await fetch(mirrorURL(base, target.path), {
      mode: "cors",
      credentials: "omit",
      cache: "force-cache",
    })
    if (!resp.ok) return bundled()
    const bytes = await resp.arrayBuffer()
    const digest = hex(await crypto.subtle.digest("SHA-256", bytes))
    if (digest !== localTarget.sha256) return bundled()
    const url = URL.createObjectURL(new Blob([bytes], { type: "text/javascript" }))
    try {
      return (await import(/* @vite-ignore */ url)) as typeof import("ghostty-web")
    } finally {
      URL.revokeObjectURL(url)
    }
  } catch {
    return bundled()
  }
}
