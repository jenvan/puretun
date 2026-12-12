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
  return readCookie("puretun_csrf") || readCookie("__Host-puretun_csrf")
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

export const api = {
  get: <T>(path: string) => request<T>("GET", path),
  post: <T>(path: string, body?: unknown) => request<T>("POST", path, body),
  patch: <T>(path: string, body?: unknown) => request<T>("PATCH", path, body),
  del: <T>(path: string) => request<T>("DELETE", path),
}

export interface Me {
  username: string
  role: string
  enabled: boolean
  expires_at?: string
  allowed_ports: number[]
  quotas: { max_connections: number; max_mappings: number; allow_tcp: boolean }
  totp_enabled: boolean
  pending_totp: boolean
  recovery_codes: number
  active_sessions: number
  reauth_fresh: boolean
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
