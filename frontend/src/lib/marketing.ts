import { reactive } from "vue"

/** 官网首页域名默认值；可通过 /api/site 获取管理后台或环境变量配置。 */
export const DEFAULT_MARKETING_HOSTS = ["puretun.cn"]

export const marketingState = reactive<{ hosts: string[] }>({
  hosts: [...DEFAULT_MARKETING_HOSTS],
})

export async function loadMarketingConfig(): Promise<void> {
  try {
    const resp = await fetch("/api/site", { credentials: "same-origin", headers: { Accept: "application/json" } })
    if (!resp.ok) return
    const data = await resp.json() as { homepage_hosts?: unknown }
    if (!Array.isArray(data.homepage_hosts)) return
    const hosts = data.homepage_hosts
      .filter((host): host is string => typeof host === "string")
      .map(normalizeHost)
      .filter(Boolean)
    marketingState.hosts = [...new Set(hosts)]
  } catch {
    // 站点配置接口不可用时保持默认首页域名，不影响控制台登录。
  }
}

function normalizeHost(hostname: string): string {
  return hostname.trim().replace(/\.$/, "").toLowerCase()
}

export function isMarketingHost(hostname = typeof window !== "undefined" ? window.location.hostname : ""): boolean {
  return marketingState.hosts.includes(normalizeHost(hostname))
}
