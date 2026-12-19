/** 仅官网根域展示软件介绍首页；子域和本地开发域名保持控制台入口。 */
export const MARKETING_HOST = "puretun.cn"

export function isMarketingHost(hostname = typeof window !== "undefined" ? window.location.hostname : ""): boolean {
  return hostname.replace(/\.$/, "").toLowerCase() === MARKETING_HOST
}
