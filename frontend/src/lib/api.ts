export interface ApiErrorBody {
  error?: { code?: string; message?: string }
}

export class ApiError extends Error {
  status: number
  code: string
  constructor(status: number, code: string, message: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

function readCookie(name: string): string {
  const parts = document.cookie.split(";").map((v) => v.trim())
  for (const part of parts) {
    const [k, ...rest] = part.split("=")
    if (k === name) return decodeURIComponent(rest.join("="))
  }
  return ""
}

function csrfToken(): string {
  // HTTPS 下服务端只读写 __Host- 前缀；HTTP 遗留的无前缀 cookie 也会随请求
  // 发送，必须优先当前协议对应的名字，否则会把旧 token 发给新协议。
  if (window.location.protocol === "https:") {
    return readCookie("__Host-puretun_csrf")
  }
  return readCookie("puretun_csrf")
}

let csrfReady: Promise<void> | null = null

async function ensureCSRF(): Promise<void> {
  if (csrfToken()) return
  if (!csrfReady) {
    csrfReady = fetch("/api/auth/csrf", { credentials: "same-origin" })
      .then(() => undefined)
      .finally(() => {
        csrfReady = null
      })
  }
  await csrfReady
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  await ensureCSRF()
  const headers: Record<string, string> = { Accept: "application/json" }
  if (body !== undefined) headers["Content-Type"] = "application/json"
  const token = csrfToken()
  if (token && method !== "GET") headers["X-CSRF-Token"] = token
  const resp = await fetch(path, {
    method,
    credentials: "same-origin",
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  const text = await resp.text()
  const data = text ? JSON.parse(text) : undefined
  if (!resp.ok) {
    const err = (data as ApiErrorBody | undefined)?.error
    throw new ApiError(resp.status, err?.code ?? "request_failed", err?.message ?? `请求失败（${resp.status}）`)
  }
  return data as T
}

async function upload<T>(path: string, form: FormData): Promise<T> {
  await ensureCSRF()
  const headers: Record<string, string> = { Accept: "application/json" }
  const token = csrfToken()
  if (token) headers["X-CSRF-Token"] = token
  const resp = await fetch(path, { method: "POST", credentials: "same-origin", headers, body: form })
  const text = await resp.text()
  const data = text ? JSON.parse(text) : undefined
  if (!resp.ok) {
    const err = (data as ApiErrorBody | undefined)?.error
    throw new ApiError(resp.status, err?.code ?? "request_failed", err?.message ?? `请求失败（${resp.status}）`)
  }
  return data as T
}

export const api = {
  get: <T>(path: string) => request<T>("GET", path),
  post: <T>(path: string, body?: unknown) => request<T>("POST", path, body),
  patch: <T>(path: string, body?: unknown) => request<T>("PATCH", path, body),
  del: <T>(path: string) => request<T>("DELETE", path),
  upload: <T>(path: string, form: FormData) => upload<T>(path, form),
}

export interface Me {
  username: string
  role: string
  enabled: boolean
  expires_at?: string
  allowed_ports: number[]
  quotas: { max_connections: number; max_mappings: number; allow_tcp: boolean; allow_http: boolean }
  totp_enabled: boolean
  pending_totp: boolean
  recovery_codes: number
  active_sessions: number
  reauth_fresh: boolean
  assets_base_url?: string
  subdomain_prefix?: string
  pwa_manifest_token?: string
}

export interface SSHKey {
  id: number
  name: string
  algorithm: string
  public_key: string
  fingerprint: string
  enabled: boolean
  created_at: string
}

export interface WebSession {
  id: string
  created_at: string
  expires_at: string
  last_seen_at: string
  ip: string
  user_agent: string
  current: boolean
}

export interface MappingCard {
  id: string
  username: string
  name: string
  group: string
  protocol: "http" | "tcp" | "ssh" | "vnc" | "rdp"
  target_host: string
  target_port: number
  enabled: boolean
  anonymous: boolean
  subdomain?: string
  tcp_mode: "none" | "auto" | "fixed"
  tcp_port?: number
  tcp_access: "direct" | "ssh"
  rewrite_host: boolean
  revision: number
  created_at: string
  updated_at: string
  online: boolean
  url?: string
  public_address?: string
  command: string
  bytes_in: number
  bytes_out: number
  web_path?: string
  ssh_host: string
  ssh_port: number
}

export interface MappingKey {
  id: number
  mapping_id: string
  name: string
  algorithm: string
  public_key: string
  fingerprint: string
  enabled: boolean
  created_at: string
}

export interface MappingUpdateResult {
  mapping: MappingCard
  restart_required: boolean
  reason?: string
}

export interface AdminUser {
  Username: string
  Role: string
  Enabled?: boolean
  Duration: number
  Expiry: number
  AllowedPorts: number[]
  MaxConnections?: number
  MaxMappings?: number
  AllowTCP?: boolean
  AllowEgress?: boolean
  AllowHTTP?: boolean
  SubdomainPrefix?: string
  allow_http_effective: boolean
  allow_tcp_effective: boolean
  TOTPEnabled: boolean
  online_connections: number
  mapping_count: number
  CreatedAt?: string
  Note?: string
}

export interface AdminOverview {
  users_total: number
  users_online: number
  connections_online: number
  mappings_total: number
  mappings_online: number
  top_users: { username: string; bytes_in: number; bytes_out: number }[]
  certs: CertInfo[]
  version: string
  build_time: string
  refresh_seconds: number
}

export interface AdminConnection {
  id: string
  username: string
  remote_addr: string
  started_at: string
  expires_at?: string
  bindings: {
    id: string
    mapping_id?: string
    type: string
    protocol: string
    subdomain?: string
    port?: number
    logical_port?: number
    enabled: boolean
    bytes_in: number
    bytes_out: number
  }[]
}

export interface CertInfo {
  subject: string
  issuer: string
  dns_names: string[]
  not_before: string
  not_after: string
}

export interface AuditLog {
  id: number
  at: string
  actor: string
  action: string
  target_type: string
  target_id: string
  outcome: string
  ip: string
  detail?: string
}

export interface SettingsView {
  revision: number
  applied_revision: number
  status: string
  effective?: Record<string, { source: string; value?: unknown; managed: boolean; secret?: boolean; configured?: boolean }>
  desired?: Record<string, { source: string; value?: unknown; managed: boolean; secret?: boolean; configured?: boolean }>
}

export interface BackupInfo {
  name: string
  size: number
  created_at: string
}
