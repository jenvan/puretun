import { reactive } from "vue"
import { api, ApiError, type Me } from "./api"

export const state = reactive<{ me: Me | null; loaded: boolean; needsSetup: boolean }>({
  me: null,
  loaded: false,
  needsSetup: false,
})

export async function refreshMe(): Promise<void> {
  try {
    state.me = await api.get<Me>("/api/me")
    state.needsSetup = false
  } catch (err) {
    state.me = null
    if (err instanceof ApiError && err.status === 401) {
      try {
        const status = await api.get<{ needs_setup: boolean }>("/api/setup/status")
        state.needsSetup = status.needs_setup
      } catch {
        state.needsSetup = false
      }
    }
  } finally {
    state.loaded = true
  }
}

export async function login(username: string, password: string): Promise<boolean> {
  const resp = await api.post<{ username: string; totp_required: boolean }>("/api/auth/login", { username, password })
  state.me = null
  return resp.totp_required
}

export async function completeTOTP(code: string): Promise<void> {
  await api.post("/api/auth/totp", { code })
  await refreshMe()
}

export async function logout(): Promise<void> {
  try {
    await api.post("/api/auth/logout")
  } finally {
    state.me = null
    state.loaded = false
  }
}
