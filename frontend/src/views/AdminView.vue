<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from "vue"
import { useRouter } from "vue-router"
import { Activity, ArrowLeft, ChevronDown, Download, Info, Link2, Moon, Sun, Users } from "lucide-vue-next"
import {
  api,
  ApiError,
  type AdminConnection,
  type AdminOverview,
  type AdminUser,
  type AuditLog,
  type BackupInfo,
  type CertInfo,
  type MappingCard,
  type SettingsView,
} from "@/lib/api"
import { logout, refreshMe, state } from "@/lib/session"
import BrandLogo from "@/components/BrandLogo.vue"
import { currentTheme, toggleTheme } from "@/lib/theme"
import Button from "@/components/ui/Button.vue"
import Input from "@/components/ui/Input.vue"
import Label from "@/components/ui/Label.vue"
import Alert from "@/components/ui/Alert.vue"
import Badge from "@/components/ui/Badge.vue"
import Switch from "@/components/ui/Switch.vue"

type Tab = "overview" | "users" | "mappings" | "connections" | "certs" | "settings" | "audit"
const tab = ref<Tab>("overview")
const tabs: { id: Tab; label: string }[] = [
  { id: "overview", label: "概览" },
  { id: "users", label: "用户" },
  { id: "mappings", label: "映射" },
  { id: "connections", label: "连接" },
  { id: "certs", label: "证书" },
  { id: "settings", label: "设置" },
  { id: "audit", label: "审计" },
]
const router = useRouter()
const theme = ref(currentTheme())
const mobileNavOpen = ref(false)
const currentTabLabel = computed(() => tabs.find((t) => t.id === tab.value)?.label ?? "导航")

const error = ref("")
const notice = ref("")
const busy = ref(false)
function report(err: unknown, fallback = "操作失败") {
  error.value = err instanceof ApiError ? err.message : fallback
}
function clearMessages() {
  error.value = ""
  notice.value = ""
}
const reauthPassword = ref("")
const reauthCode = ref("")
const reauthBusy = ref(false)
async function doAdminReauth() {
  clearMessages()
  reauthBusy.value = true
  try {
    await api.post("/api/auth/reauth", { password: reauthPassword.value, code: reauthCode.value.trim() })
    reauthPassword.value = ""
    reauthCode.value = ""
    await refreshMe()
    notice.value = "重新验证成功，可执行敏感管理操作。"
  } catch (err) {
    report(err, "重新验证失败")
  } finally {
    reauthBusy.value = false
  }
}

const overview = ref<AdminOverview | null>(null)
const users = ref<AdminUser[]>([])
const mappings = ref<MappingCard[]>([])
const connections = ref<AdminConnection[]>([])
const settings = ref<SettingsView | null>(null)
const settingSourceFilter = ref("")
const audit = ref<AuditLog[]>([])
const backups = ref<BackupInfo[]>([])
const pendingRestore = ref("")
const restoreFile = ref<File | null>(null)
const restoreBusy = ref(false)
const restoreInput = ref<HTMLInputElement | null>(null)
const activeCerts = ref<CertInfo[]>([])
const uploadedCerts = ref<{ id: string; name: string; not_after: string; created_at: string }[]>([])
const auditFilter = reactive({ actor: "", action: "" })
const auditPage = ref(1)
const auditPageSize = 20
const auditTotal = ref(0)
const auditPages = computed(() => Math.max(1, Math.ceil(auditTotal.value / auditPageSize)))
const createForm = reactive({ username: "", password: "" })

async function loadOverview() {
  overview.value = await api.get<AdminOverview>("/api/admin/overview")
  activeCerts.value = overview.value.certs ?? []
}
async function loadUsers() {
  users.value = (await api.get<{ users: AdminUser[] }>("/api/admin/users")).users ?? []
}
async function loadMappings() {
  mappings.value = (await api.get<{ mappings: MappingCard[] }>("/api/admin/mappings")).mappings ?? []
}
async function loadConnections() {
  connections.value = (await api.get<{ connections: AdminConnection[] }>("/api/admin/connections")).connections ?? []
}
async function loadCerts() {
  const resp = await api.get<{ certs: CertInfo[]; uploaded: { id: string; name: string; not_after: string; created_at: string }[] }>("/api/admin/certs")
  activeCerts.value = resp.certs ?? []
  uploadedCerts.value = resp.uploaded ?? []
}
async function loadSettings() {
  settings.value = await api.get<SettingsView>("/api/admin/settings")
  const resp = await api.get<{ backups: BackupInfo[]; pending_restore?: string }>("/api/admin/backups")
  backups.value = resp.backups ?? []
  pendingRestore.value = resp.pending_restore ?? ""
}
async function loadAudit(page = auditPage.value) {
  auditPage.value = page
  const params = new URLSearchParams()
  params.set("limit", String(auditPageSize))
  params.set("offset", String((page - 1) * auditPageSize))
  if (auditFilter.actor) params.set("actor", auditFilter.actor)
  if (auditFilter.action) params.set("action", auditFilter.action)
  const resp = await api.get<{ audit: AuditLog[]; total: number }>(`/api/admin/audit?${params.toString()}`)
  audit.value = resp.audit ?? []
  auditTotal.value = resp.total ?? 0
}

async function loadTab() {
  clearMessages()
  try {
    if (tab.value === "overview") await loadOverview()
    if (tab.value === "users") await loadUsers()
    if (tab.value === "mappings") await loadMappings()
    if (tab.value === "connections") await loadConnections()
    if (tab.value === "certs") await loadCerts()
    if (tab.value === "settings") await loadSettings()
    if (tab.value === "audit") await loadAudit()
  } catch (err) {
    report(err, "读取管理数据失败")
  }
}
function switchTab(next: Tab) {
  tab.value = next
  if (next === "audit") auditPage.value = 1
  mobileNavOpen.value = false
  void loadTab()
}
function switchTheme() {
  theme.value = toggleTheme()
}
async function signOut() {
  await logout()
  await router.push({ name: "login" })
}

async function createUser() {
  clearMessages()
  busy.value = true
  try {
    await api.post("/api/admin/users", { Username: createForm.username.trim(), Password: createForm.password })
    createForm.username = ""
    createForm.password = ""
    notice.value = "用户已创建，可在列表中继续配置权限。"
    await loadUsers()
  } catch (err) {
    report(err, "创建用户失败")
  } finally {
    busy.value = false
  }
}

// --- 用户编辑 ---
const editorUser = ref<AdminUser | null>(null)
const userForm = reactive({
  enabled: true,
  prefix: "",
  allowHTTP: true,
  allowTCP: true,
  allowEgress: false,
  allowedPorts: "",
  maxConnections: "" as number | "",
  maxMappings: "" as number | "",
  durationValue: 2 as number | "",
  durationUnit: "h",
  expiry: "",
  password: "",
})
const units = [
  { value: "m", label: "分钟", seconds: 60 },
  { value: "h", label: "小时", seconds: 3600 },
  { value: "d", label: "天", seconds: 86400 },
]
function durationString(value: number | "", unit: string): string {
  if (value === "" || Number(value) <= 0) return "0s"
  const u = units.find((x) => x.value === unit)?.seconds ?? 3600
  return `${Number(value) * u}s`
}
function durationParts(ns: number): { value: number | ""; unit: string } {
  if (!ns) return { value: "", unit: "h" }
  const seconds = ns / 1e9
  if (seconds % 86400 === 0) return { value: seconds / 86400, unit: "d" }
  if (seconds % 3600 === 0) return { value: seconds / 3600, unit: "h" }
  return { value: Math.max(1, Math.round(seconds / 60)), unit: "m" }
}
function toDateInput(value: string | number | Date): string {
  const d = new Date(value)
  if (Number.isNaN(d.getTime())) return ""
  const pad = (n: number) => String(n).padStart(2, "0")
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
}
function openUserEditor(user: AdminUser) {
  editorUser.value = user
  const parts = durationParts(user.Duration ?? 0)
  const expiryAt = user.CreatedAt && user.Expiry ? new Date(new Date(user.CreatedAt).getTime() + Number(user.Expiry) / 1e6) : null
  Object.assign(userForm, {
    enabled: user.Enabled ?? true,
    prefix: user.SubdomainPrefix ?? "",
    allowHTTP: user.allow_http_effective,
    allowTCP: user.allow_tcp_effective,
    allowEgress: user.AllowEgress ?? false,
    allowedPorts: (user.AllowedPorts ?? []).join(", "),
    maxConnections: user.MaxConnections ?? "",
    maxMappings: user.MaxMappings ?? "",
    durationValue: parts.value,
    durationUnit: parts.unit,
    expiry: expiryAt ? toDateInput(expiryAt) : "",
    password: "",
  })
  clearMessages()
}
async function saveUser() {
  if (!editorUser.value) return
  clearMessages()
  busy.value = true
  try {
    const ports = userForm.allowedPorts
      .split(/[\s,，]+/)
      .map((v) => Number(v))
      .filter((v) => Number.isInteger(v) && v > 0 && v <= 65535)
    const patch: Record<string, unknown> = {
      enabled: userForm.enabled,
      subdomain_prefix: userForm.prefix.trim(),
      allow_http: userForm.allowHTTP,
      allow_tcp: userForm.allowTCP,
      allow_egress: userForm.allowEgress,
      allowed_ports: ports,
      duration: durationString(userForm.durationValue, userForm.durationUnit),
      expiry_at: userForm.expiry ? new Date(userForm.expiry + "T23:59:59").toISOString() : "",
    }
    if (userForm.maxConnections !== "") patch.max_connections = Number(userForm.maxConnections)
    if (userForm.maxMappings !== "") patch.max_mappings = Number(userForm.maxMappings)
    if (userForm.password) patch.password = userForm.password
    await api.patch(`/api/admin/users/${encodeURIComponent(editorUser.value.Username)}`, patch)
    notice.value = "用户设置已保存。"
    editorUser.value = null
    await loadUsers()
  } catch (err) {
    report(err, "保存用户失败")
  } finally {
    busy.value = false
  }
}
async function resetUserQuotas() {
  if (!editorUser.value) return
  clearMessages()
  try {
    await api.patch(`/api/admin/users/${encodeURIComponent(editorUser.value.Username)}`, { reset_quotas: true })
    notice.value = "配额已恢复全局默认。"
    await loadUsers()
    const fresh = users.value.find((u) => u.Username === editorUser.value?.Username)
    if (fresh) openUserEditor(fresh)
  } catch (err) {
    report(err, "重置配额失败")
  }
}
async function toggleUser(user: AdminUser) {
  clearMessages()
  try {
    await api.patch(`/api/admin/users/${encodeURIComponent(user.Username)}`, { enabled: !(user.Enabled ?? true) })
    await loadUsers()
  } catch (err) {
    report(err, "更新用户失败")
  }
}
async function resetTOTP(user: AdminUser) {
  if (!window.confirm(`清除 ${user.Username} 的两步验证与恢复码？`)) return
  clearMessages()
  try {
    await api.post(`/api/admin/users/${encodeURIComponent(user.Username)}/reset-totp`)
    notice.value = "已清除两步验证。"
    await loadUsers()
  } catch (err) {
    report(err, "清除两步验证失败")
  }
}
async function deleteUser(user: AdminUser) {
  if (!window.confirm(`删除用户 ${user.Username}？其映射与公钥会一并删除。`)) return
  clearMessages()
  try {
    await api.del(`/api/admin/users/${encodeURIComponent(user.Username)}`)
    await loadUsers()
  } catch (err) {
    report(err, "删除用户失败")
  }
}

// --- 映射与连接 ---
async function toggleMapping(m: MappingCard) {
  clearMessages()
  try {
    await api.post(`/api/admin/mappings/${m.id}/${m.enabled ? "disable" : "enable"}`)
    await loadMappings()
  } catch (err) {
    report(err, "更新映射失败")
  }
}
async function deleteMapping(m: MappingCard) {
  if (!window.confirm(`删除映射 ${m.name}？`)) return
  clearMessages()
  try {
    await api.del(`/api/admin/mappings/${m.id}`)
    await loadMappings()
  } catch (err) {
    report(err, "删除映射失败")
  }
}
const durationTarget = ref<AdminConnection | null>(null)
const durationForm = reactive({ value: 30 as number | "", unit: "m" })
function openDuration(c: AdminConnection) {
  durationTarget.value = c
  durationForm.value = 30
  durationForm.unit = "m"
}
async function adjustConnection(extend: boolean) {
  if (!durationTarget.value) return
  clearMessages()
  try {
    const duration = durationString(durationForm.value, durationForm.unit)
    await api.post(`/api/admin/connections/${durationTarget.value.id}/${extend ? "extend" : "shrink"}`, { duration })
    durationTarget.value = null
    await loadConnections()
  } catch (err) {
    report(err, "调整连接失败")
  }
}
async function kickConnection(c: AdminConnection) {
  if (!window.confirm(`断开 ${c.username} 的连接 ${c.id.slice(0, 8)}？`)) return
  clearMessages()
  try {
    await api.del(`/api/admin/connections/${c.id}`)
    await loadConnections()
  } catch (err) {
    report(err, "断开连接失败")
  }
}

// --- 证书 ---
const certForm = reactive({ name: "", cert: "", key: "" })
async function uploadCert() {
  clearMessages()
  busy.value = true
  try {
    await api.post("/api/admin/certs", { name: certForm.name.trim(), cert: certForm.cert, key: certForm.key })
    certForm.name = ""
    certForm.cert = ""
    certForm.key = ""
    notice.value = "证书已上传并热加载；上传证书优先于配置文件证书。"
    await loadCerts()
  } catch (err) {
    report(err, "上传证书失败")
  } finally {
    busy.value = false
  }
}
async function deleteCert(id: string) {
  if (!window.confirm("删除该上传证书并热加载？")) return
  clearMessages()
  try {
    await api.del(`/api/admin/certs/${encodeURIComponent(id)}`)
    notice.value = "证书已删除并热加载。"
    await loadCerts()
  } catch (err) {
    report(err, "删除证书失败")
  }
}
async function reloadCerts() {
  clearMessages()
  try {
    await api.post("/api/admin/certs/reload")
    notice.value = "证书已重新加载。"
    await loadCerts()
  } catch (err) {
    report(err, "证书加载失败（已保留旧证书）")
  }
}

// --- 设置/审计 ---
async function editSetting(key: string) {
  if (!settings.value) return
  const existing = settings.value.desired?.[key]
  const value = window.prompt(`设置 ${key}（留空删除覆盖）`, existing?.value ? String(existing.value) : "")
  if (value === null) return
  clearMessages()
  try {
    await api.patch(`/api/admin/settings/${encodeURIComponent(key)}`, {
      revision: settings.value.revision,
      ...(value === "" ? { unset: true } : { value }),
    })
    notice.value = "设置已保存；可热生效项立即生效。"
    await loadSettings()
  } catch (err) {
    report(err, "保存设置失败")
  }
}
function onRestoreFile(event: Event) {
  const input = event.target as HTMLInputElement
  restoreFile.value = input.files?.[0] ?? null
}

async function uploadRestore() {
  if (!restoreFile.value) return
  if (!window.confirm(`将使用文件「${restoreFile.value.name}」替换当前数据库。上传后需要重启服务才会生效，是否继续？`)) return
  clearMessages()
  restoreBusy.value = true
  try {
    const form = new FormData()
    form.append("file", restoreFile.value)
    const resp = await api.upload<{ name: string; message: string }>("/api/admin/backups/restore", form)
    notice.value = resp.message
    restoreFile.value = null
    if (restoreInput.value) restoreInput.value.value = ""
    await loadSettings()
  } catch (err) {
    report(err, "导入备份失败")
  } finally {
    restoreBusy.value = false
  }
}

async function createBackup() {
  clearMessages()
  try {
    await api.post("/api/admin/backups")
    notice.value = "已生成一致性备份。"
    await loadSettings()
  } catch (err) {
    report(err, "备份失败")
  }
}
function formatBytes(n: number): string {
  if (!n) return "0 B"
  const units = ["B", "KiB", "MiB", "GiB"]
  let v = n
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v.toFixed(i === 0 ? 0 : 1)} ${units[i]}`
}
const effectiveRows = computed(() => {
  const s = settings.value
  if (!s?.effective) return []
  return Object.entries(s.effective).map(([key, value]) => ({ key, effective: value, desired: s.desired?.[key] }))
})
const settingSourceOptions = computed(() => {
  const counts = new Map<string, number>()
  for (const row of effectiveRows.value) {
    counts.set(row.effective.source, (counts.get(row.effective.source) ?? 0) + 1)
  }
  return [...counts.entries()]
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([source, count]) => ({ source, count }))
})
const filteredSettingRows = computed(() => {
  if (!settingSourceFilter.value) return effectiveRows.value
  return effectiveRows.value.filter((row) => row.effective.source === settingSourceFilter.value)
})
watch(settingSourceOptions, (options) => {
  if (settingSourceFilter.value && !options.some((item) => item.source === settingSourceFilter.value)) {
    settingSourceFilter.value = ""
  }
})

onMounted(loadTab)
</script>

<template>
  <div class="min-h-screen bg-neutral-50 text-neutral-900 dark:bg-neutral-950 dark:text-neutral-100">
    <header class="sticky top-0 z-30 border-b border-neutral-200/80 bg-white/90 backdrop-blur dark:border-neutral-800/80 dark:bg-neutral-950/90">
      <div class="mx-auto flex h-16 max-w-7xl items-center justify-between gap-3 px-4">
        <div class="flex items-center gap-3">
          <BrandLogo :size="28" />
          <span class="rounded-full bg-blue-50 px-2 py-0.5 text-[11px] font-medium text-blue-700 dark:bg-blue-950 dark:text-blue-300">管理后台</span>
        </div>
        <div class="flex items-center gap-2 text-sm">
          <RouterLink to="/mappings" class="inline-flex h-8 items-center gap-1 rounded-lg border border-neutral-300 px-2.5 text-xs text-neutral-600 hover:bg-neutral-100 dark:border-neutral-700 dark:text-neutral-300 dark:hover:bg-neutral-800">
            <ArrowLeft class="h-3.5 w-3.5" /> 用户面板
          </RouterLink>
          <button type="button" class="text-neutral-500 hover:text-neutral-900 dark:text-neutral-400 dark:hover:text-neutral-100" :aria-label="theme === 'dark' ? '浅色' : '深色'" @click="switchTheme">
            <Sun v-if="theme === 'dark'" class="h-3.5 w-3.5" /><Moon v-else class="h-3.5 w-3.5" />
          </button>
          <span class="hidden text-xs text-neutral-500 sm:inline">{{ state.me?.username }}</span>
          <button type="button" class="text-xs text-neutral-500 hover:text-neutral-900 dark:hover:text-neutral-100" @click="signOut">退出</button>
        </div>
      </div>
      <!-- 桌面端 Tab 导航 -->
      <div class="hidden border-t border-neutral-100 sm:block dark:border-neutral-900">
        <div class="mx-auto max-w-7xl overflow-x-auto px-4">
          <div class="flex gap-6 text-sm">
            <button
              v-for="t in tabs"
              :key="t.id"
              type="button"
              class="shrink-0 border-b-2 py-3 transition-colors"
              :class="tab === t.id ? 'border-blue-600 text-neutral-900 dark:border-blue-400 dark:text-neutral-100' : 'border-transparent text-neutral-500 hover:text-neutral-900 dark:text-neutral-400 dark:hover:text-neutral-100'"
              @click="switchTab(t.id)"
            >
              {{ t.label }}
            </button>
          </div>
        </div>
      </div>

      <!-- 手机端折叠导航 -->
      <div class="relative border-t border-neutral-100 px-4 py-2 sm:hidden dark:border-neutral-900">
        <button
          type="button"
          class="flex w-full items-center justify-between rounded-lg border border-neutral-200 bg-white px-3 py-2 text-sm dark:border-neutral-700 dark:bg-neutral-900"
          :aria-expanded="mobileNavOpen"
          aria-label="切换管理页面"
          @click="mobileNavOpen = !mobileNavOpen"
        >
          <span>{{ currentTabLabel }}</span>
          <ChevronDown class="h-4 w-4 text-neutral-400 transition-transform" :class="mobileNavOpen ? 'rotate-180' : ''" />
        </button>
        <div
          v-if="mobileNavOpen"
          class="absolute inset-x-4 top-full z-40 mt-1 overflow-hidden rounded-xl border border-neutral-200 bg-white p-1 shadow-2xl dark:border-neutral-700 dark:bg-neutral-900"
        >
          <button
            v-for="t in tabs"
            :key="t.id"
            type="button"
            class="flex w-full items-center justify-between rounded-lg px-3 py-2 text-left text-sm transition-colors"
            :class="tab === t.id ? 'bg-blue-50 font-medium text-blue-700 dark:bg-blue-950 dark:text-blue-300' : 'text-neutral-600 hover:bg-neutral-100 dark:text-neutral-400 dark:hover:bg-neutral-800'"
            @click="switchTab(t.id)"
          >
            {{ t.label }}
          </button>
        </div>
      </div>
    </header>

    <main class="mx-auto max-w-7xl space-y-5 px-4 py-6">
      <Alert v-if="error" tone="error">{{ error }}</Alert>
      <Alert v-if="notice" tone="success">{{ notice }}</Alert>
      <div v-if="state.me && !state.me.reauth_fresh" class="rounded-2xl border border-amber-200 bg-amber-50 p-4 text-sm dark:border-amber-900 dark:bg-amber-950">
        <h2 class="font-semibold">敏感管理操作需重新验证</h2>
        <p class="mt-1 text-xs text-amber-800 dark:text-amber-200">管理员重置密码或 TOTP 前需要重新验证身份，有效期 5 分钟。</p>
        <form class="mt-3 grid gap-2 sm:grid-cols-3" @submit.prevent="doAdminReauth">
          <div class="space-y-1.5"><Label>当前密码</Label><Input v-model="reauthPassword" type="password" autocomplete="current-password" required /></div>
          <div v-if="state.me.totp_enabled" class="space-y-1.5"><Label>动态码 / 恢复码</Label><Input v-model="reauthCode" autocomplete="one-time-code" placeholder="可选填恢复码" /></div>
          <div class="flex items-end"><Button type="submit" :disabled="reauthBusy">{{ reauthBusy ? "验证中…" : "重新验证" }}</Button></div>
        </form>
      </div>

      <template v-if="tab === 'overview' && overview">
        <div class="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          <div class="rounded-2xl border border-neutral-200/90 bg-white p-4 shadow-sm sm:p-6 dark:border-neutral-800 dark:bg-neutral-900">
            <div class="flex items-start justify-between gap-3">
              <div><p class="text-xs text-neutral-500">在线用户</p><p class="mt-2 text-3xl font-semibold tracking-tight">{{ overview.users_online }}</p><p class="mt-1 text-xs text-neutral-500">共 {{ overview.users_total }}</p></div>
              <span class="grid h-10 w-10 shrink-0 place-items-center rounded-xl bg-blue-50 text-blue-600 dark:bg-blue-950 dark:text-blue-300"><Users class="h-5 w-5" /></span>
            </div>
          </div>
          <div class="rounded-2xl border border-neutral-200/90 bg-white p-4 shadow-sm sm:p-6 dark:border-neutral-800 dark:bg-neutral-900">
            <div class="flex items-start justify-between gap-3">
              <div><p class="text-xs text-neutral-500">在线连接</p><p class="mt-2 text-3xl font-semibold tracking-tight">{{ overview.connections_online }}</p></div>
              <span class="grid h-10 w-10 shrink-0 place-items-center rounded-xl bg-emerald-50 text-emerald-600 dark:bg-emerald-950 dark:text-emerald-300"><Activity class="h-5 w-5" /></span>
            </div>
          </div>
          <div class="rounded-2xl border border-neutral-200/90 bg-white p-4 shadow-sm sm:p-6 dark:border-neutral-800 dark:bg-neutral-900">
            <div class="flex items-start justify-between gap-3">
              <div><p class="text-xs text-neutral-500">在线映射</p><p class="mt-2 text-3xl font-semibold tracking-tight">{{ overview.mappings_online }}</p><p class="mt-1 text-xs text-neutral-500">共 {{ overview.mappings_total }}</p></div>
              <span class="grid h-10 w-10 shrink-0 place-items-center rounded-xl bg-violet-50 text-violet-600 dark:bg-violet-950 dark:text-violet-300"><Link2 class="h-5 w-5" /></span>
            </div>
          </div>
          <div class="rounded-2xl border border-neutral-200/90 bg-white p-4 shadow-sm sm:p-6 dark:border-neutral-800 dark:bg-neutral-900">
            <div class="flex items-start justify-between gap-3">
              <div class="min-w-0"><p class="text-xs text-neutral-500">版本</p><p class="mt-2 truncate text-sm font-semibold" :title="overview.version">{{ overview.version }}</p><p class="mt-1 text-xs text-neutral-500">{{ overview.build_time }}</p></div>
              <span class="grid h-10 w-10 shrink-0 place-items-center rounded-xl bg-amber-50 text-amber-600 dark:bg-amber-950 dark:text-amber-300"><Info class="h-5 w-5" /></span>
            </div>
          </div>
        </div>
        <div class="grid gap-3 lg:grid-cols-2">
          <div class="rounded-2xl border border-neutral-200/90 bg-white p-4 shadow-sm sm:p-6 dark:border-neutral-800 dark:bg-neutral-900">
            <h2 class="text-lg font-semibold">近 7 天 Top 用户</h2>
            <ul class="mt-2 space-y-1 text-sm"><li v-for="u in overview.top_users" :key="u.username" class="flex justify-between"><span>{{ u.username }}</span><span class="font-mono text-xs text-neutral-500">↓{{ formatBytes(u.bytes_in) }} ↑{{ formatBytes(u.bytes_out) }}</span></li><li v-if="!overview.top_users.length" class="text-neutral-500">暂无汇总。</li></ul>
          </div>
          <div class="rounded-2xl border border-neutral-200/90 bg-white p-4 shadow-sm sm:p-6 dark:border-neutral-800 dark:bg-neutral-900">
            <h2 class="text-lg font-semibold">证书</h2>
            <ul class="mt-2 space-y-1 text-sm"><li v-for="c in activeCerts" :key="c.subject" class="flex justify-between gap-2"><span class="truncate">{{ c.dns_names?.join(", ") || c.subject }}</span><span class="text-xs text-neutral-500">{{ new Date(c.not_after).toLocaleDateString() }}</span></li><li v-if="!activeCerts.length" class="text-neutral-500">未加载证书。</li></ul>
          </div>
        </div>
      </template>

      <template v-if="tab === 'users'">
        <div class="rounded-2xl border border-neutral-200/90 bg-white p-4 shadow-sm sm:p-6 dark:border-neutral-800 dark:bg-neutral-900">
          <h2 class="text-lg font-semibold">新建用户</h2>
          <form class="mt-2 grid gap-2 sm:grid-cols-[1fr_1fr_auto]" @submit.prevent="createUser">
            <Input v-model="createForm.username" required placeholder="用户名" />
            <Input v-model="createForm.password" type="password" required placeholder="初始密码（12+ 字节）" />
            <Button type="submit" :disabled="busy">创建</Button>
          </form>
        </div>
        <div class="hidden overflow-x-auto rounded-2xl border border-neutral-200 bg-white md:block dark:border-neutral-800 dark:bg-neutral-900">
          <table class="w-full min-w-[760px] text-left text-sm">
            <thead class="text-xs text-neutral-500"><tr class="border-b border-neutral-200 bg-neutral-50/70 dark:border-neutral-800 dark:bg-neutral-900/60"><th class="p-3">用户</th><th>前缀</th><th>权限</th><th>映射</th><th>有效期</th><th>状态</th><th class="pr-3 text-right">操作</th></tr></thead>
            <tbody>
              <tr v-for="u in users" :key="u.Username" class="border-b border-neutral-100 transition-colors hover:bg-neutral-50 dark:border-neutral-900 dark:hover:bg-neutral-900/50">
                <td class="p-3 font-medium">{{ u.Username }}</td>
                <td class="font-mono text-xs">{{ u.SubdomainPrefix || "-" }}</td>
                <td class="text-xs">HTTP {{ u.allow_http_effective ? "✓" : "✕" }} · TCP {{ u.allow_tcp_effective ? "✓" : "✕" }}</td>
                <td>{{ u.mapping_count }}</td>
                <td class="text-xs">{{ u.CreatedAt && u.Expiry ? new Date(new Date(u.CreatedAt).getTime() + Number(u.Expiry) / 1e6).toLocaleDateString() : "不限" }}</td>
                <td>
                  <div class="flex items-center gap-2">
                    <span class="whitespace-nowrap text-xs text-neutral-500">{{ (u.Enabled ?? true) ? "启用" : "停用" }}</span>
                    <Switch
                      :model-value="u.Enabled ?? true"
                      :label="`${(u.Enabled ?? true) ? '停用' : '启用'} ${u.Username}`"
                      @update:model-value="toggleUser(u)"
                    />
                  </div>
                </td>
                <td class="space-x-1 p-3 text-right">
                  <Button size="sm" variant="outline" @click="openUserEditor(u)">编辑</Button>
                  <Button size="sm" variant="destructive" @click="deleteUser(u)">删除</Button>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
        <div class="space-y-3 md:hidden">
          <div v-for="u in users" :key="u.Username" class="rounded-2xl border border-neutral-200/90 bg-white p-4 shadow-sm dark:border-neutral-800 dark:bg-neutral-900">
            <div class="flex items-start justify-between gap-3">
              <div class="min-w-0">
                <p class="truncate font-medium">{{ u.Username }}</p>
                <p class="mt-0.5 text-xs text-neutral-500">{{ u.SubdomainPrefix ? `子域前缀 ${u.SubdomainPrefix}` : "未设置子域前缀" }}</p>
              </div>
            </div>
            <div class="mt-3 grid grid-cols-2 gap-2 rounded-lg bg-neutral-50 p-3 text-xs dark:bg-neutral-950/50">
              <div><p class="text-neutral-500">权限</p><p class="mt-1">HTTP {{ u.allow_http_effective ? "✓" : "✕" }} · TCP {{ u.allow_tcp_effective ? "✓" : "✕" }}</p></div>
              <div><p class="text-neutral-500">映射 / 有效期</p><p class="mt-1">{{ u.mapping_count }} 个 · {{ u.CreatedAt && u.Expiry ? new Date(new Date(u.CreatedAt).getTime() + Number(u.Expiry) / 1e6).toLocaleDateString() : "不限" }}</p></div>
            </div>
            <div class="mt-3 flex items-center justify-between gap-2">
              <div class="flex items-center gap-2">
                <span class="whitespace-nowrap text-xs text-neutral-500">{{ (u.Enabled ?? true) ? "启用" : "停用" }}</span>
                <Switch :model-value="u.Enabled ?? true" :label="`${(u.Enabled ?? true) ? '停用' : '启用'} ${u.Username}`" @update:model-value="toggleUser(u)" />
              </div>
              <div class="flex gap-2">
                <Button size="sm" variant="outline" @click="openUserEditor(u)">编辑</Button>
                <Button size="sm" variant="destructive" @click="deleteUser(u)">删除</Button>
              </div>
            </div>
          </div>
        </div>
      </template>

      <template v-if="tab === 'mappings'">
        <div class="hidden overflow-x-auto rounded-2xl border border-neutral-200 bg-white md:block dark:border-neutral-800 dark:bg-neutral-900">
          <table class="w-full min-w-[760px] text-left text-sm">
            <thead class="text-xs text-neutral-500"><tr class="border-b border-neutral-200 bg-neutral-50/70 dark:border-neutral-800 dark:bg-neutral-900/60"><th class="p-3">映射</th><th>用户</th><th>协议</th><th>目标</th><th>访问</th><th>状态</th><th class="pr-3 text-right">操作</th></tr></thead>
            <tbody>
              <tr v-for="m in mappings" :key="m.id" class="border-b border-neutral-100 transition-colors hover:bg-neutral-50 dark:border-neutral-900 dark:hover:bg-neutral-900/50">
                <td class="p-3">{{ m.name }}</td><td>{{ m.username }}</td><td>{{ m.protocol.toUpperCase() }}</td><td>{{ m.target_host }}:{{ m.target_port }}</td><td class="max-w-56 truncate font-mono text-xs">{{ m.url || (m.protocol === "tcp" && m.tcp_access === "ssh" ? "SSH 本地转发" : m.public_address) || "Web-only" }}</td>
                <td>
                  <div class="flex items-center gap-2">
                    <Switch :model-value="m.enabled" :label="`${m.enabled ? '停用' : '启用'} ${m.name}`" @update:model-value="toggleMapping(m)" />
                    <span class="text-xs text-neutral-500">{{ !m.enabled ? "已停用" : m.online ? "在线" : "离线" }}</span>
                  </div>
                </td>
                <td class="space-x-1 p-3 text-right"><Button size="sm" variant="destructive" @click="deleteMapping(m)">删除</Button></td>
              </tr>
            </tbody>
          </table>
        </div>
        <div class="space-y-3 md:hidden">
          <div v-for="m in mappings" :key="m.id" class="rounded-2xl border border-neutral-200/90 bg-white p-4 shadow-sm dark:border-neutral-800 dark:bg-neutral-900">
            <div class="flex items-start justify-between gap-3">
              <div class="min-w-0">
                <p class="truncate font-medium">{{ m.name }} <span class="text-xs font-normal text-neutral-500">{{ m.protocol.toUpperCase() }}</span></p>
                <p class="mt-0.5 text-xs text-neutral-500">{{ m.username }} · {{ m.target_host }}:{{ m.target_port }}</p>
              </div>
              <Switch :model-value="m.enabled" :label="`${m.enabled ? '停用' : '启用'} ${m.name}`" @update:model-value="toggleMapping(m)" />
            </div>
            <p class="mt-3 truncate font-mono text-xs text-neutral-500">{{ m.url || (m.protocol === "tcp" && m.tcp_access === "ssh" ? "SSH 本地转发" : m.public_address) || "Web-only" }}</p>
            <div class="mt-3 flex items-center justify-between">
              <span class="text-xs text-neutral-500">{{ !m.enabled ? "已停用" : m.online ? "在线" : "离线" }}</span>
              <Button size="sm" variant="destructive" @click="deleteMapping(m)">删除</Button>
            </div>
          </div>
        </div>
      </template>

      <template v-if="tab === 'connections'">
        <div class="hidden overflow-x-auto rounded-2xl border border-neutral-200 bg-white md:block dark:border-neutral-800 dark:bg-neutral-900">
          <table class="w-full min-w-[720px] text-left text-sm">
            <thead class="text-xs text-neutral-500"><tr class="border-b border-neutral-200 bg-neutral-50/70 dark:border-neutral-800 dark:bg-neutral-900/60"><th class="p-3">连接</th><th>用户</th><th>来源</th><th>到期</th><th>绑定</th><th class="pr-3 text-right">操作</th></tr></thead>
            <tbody>
              <tr v-for="c in connections" :key="c.id" class="border-b border-neutral-100 transition-colors hover:bg-neutral-50 dark:border-neutral-900 dark:hover:bg-neutral-900/50">
                <td class="p-3 font-mono text-xs">{{ c.id.slice(0, 8) }}</td><td>{{ c.username }}</td><td class="text-xs">{{ c.remote_addr }}</td><td class="text-xs">{{ c.expires_at && c.expires_at !== "0001-01-01T00:00:00Z" ? new Date(c.expires_at).toLocaleString() : "不限" }}</td><td>{{ c.bindings?.length ?? 0 }}</td>
                <td class="space-x-1 p-3 text-right"><Button size="sm" variant="outline" @click="openDuration(c)">调整时长</Button><Button size="sm" variant="destructive" @click="kickConnection(c)">踢出</Button></td>
              </tr>
            </tbody>
          </table>
        </div>
        <div class="space-y-3 md:hidden">
          <div v-for="c in connections" :key="c.id" class="rounded-2xl border border-neutral-200/90 bg-white p-4 shadow-sm dark:border-neutral-800 dark:bg-neutral-900">
            <div class="flex items-start justify-between gap-3">
              <div class="min-w-0">
                <p class="truncate font-medium">{{ c.username }}</p>
                <p class="mt-0.5 font-mono text-xs text-neutral-500">{{ c.id.slice(0, 8) }} · {{ c.remote_addr }}</p>
              </div>
              <span class="shrink-0 text-xs text-neutral-500">{{ c.bindings?.length ?? 0 }} 绑定</span>
            </div>
            <p class="mt-3 text-xs text-neutral-500">到期 {{ c.expires_at && c.expires_at !== "0001-01-01T00:00:00Z" ? new Date(c.expires_at).toLocaleString() : "不限" }}</p>
            <div class="mt-3 flex justify-end gap-2">
              <Button size="sm" variant="outline" @click="openDuration(c)">调整时长</Button>
              <Button size="sm" variant="destructive" @click="kickConnection(c)">踢出</Button>
            </div>
          </div>
        </div>
      </template>

      <template v-if="tab === 'certs'">
        <div class="rounded-2xl border border-neutral-200/90 bg-white p-4 shadow-sm sm:p-6 dark:border-neutral-800 dark:bg-neutral-900">
          <div class="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h2 class="text-lg font-semibold">根域证书</h2>
              <p class="mt-1 text-xs leading-5 text-neutral-500">“热加载”会重新读取配置文件与上传证书并原子替换，无需重启；加载失败保留旧证书。上传证书优先于配置文件证书，证书 SAN 必须包含根域名，私钥加密保存在数据库。</p>
            </div>
            <Button size="sm" variant="outline" @click="reloadCerts">重新加载</Button>
          </div>

          <div class="mt-4 grid gap-3 lg:grid-cols-2">
            <div class="rounded-xl border border-neutral-200 bg-neutral-50/60 p-4 dark:border-neutral-800 dark:bg-neutral-950/40">
              <h3 class="text-xs font-semibold uppercase tracking-wide text-neutral-500">当前生效</h3>
              <ul class="mt-3 space-y-2 text-sm">
                <li v-for="c in activeCerts" :key="c.subject" class="flex items-start justify-between gap-3">
                  <span class="min-w-0 break-all">{{ c.dns_names?.join(", ") || c.subject }}</span>
                  <span class="shrink-0 text-xs text-neutral-500">{{ new Date(c.not_after).toLocaleDateString() }}</span>
                </li>
                <li v-if="!activeCerts.length" class="text-neutral-500">未加载证书。</li>
              </ul>
            </div>
            <div class="rounded-xl border border-neutral-200 bg-neutral-50/60 p-4 dark:border-neutral-800 dark:bg-neutral-950/40">
              <h3 class="text-xs font-semibold uppercase tracking-wide text-neutral-500">上传的证书</h3>
              <ul class="mt-3 space-y-2 text-sm">
                <li v-for="c in uploadedCerts" :key="c.id" class="flex items-center justify-between gap-3">
                  <span class="min-w-0 truncate">{{ c.name }}<span class="ml-1 text-xs text-neutral-500">{{ new Date(c.not_after).toLocaleDateString() }}</span></span>
                  <Button size="sm" variant="destructive" @click="deleteCert(c.id)">删除</Button>
                </li>
                <li v-if="!uploadedCerts.length" class="text-neutral-500">尚未上传。</li>
              </ul>
            </div>
          </div>

          <div class="mt-5 border-t border-neutral-200 pt-5 dark:border-neutral-800">
            <h3 class="text-base font-semibold">上传 / 替换证书</h3>
            <p class="mt-1 text-xs text-neutral-500">同名证书会覆盖更新；请粘贴完整 PEM 内容。</p>
            <form class="mt-4 grid gap-4 lg:grid-cols-2" @submit.prevent="uploadCert">
              <div class="space-y-1.5 lg:col-span-2">
                <Label>名称（同名覆盖）</Label>
                <Input v-model="certForm.name" required placeholder="root-2027" />
              </div>
              <div class="space-y-1.5">
                <Label>证书 PEM</Label>
                <textarea v-model="certForm.cert" rows="9" required class="min-h-44 w-full rounded-md border border-neutral-300 bg-white p-2.5 font-mono text-xs outline-none focus:border-neutral-500 dark:border-neutral-700 dark:bg-neutral-950" placeholder="-----BEGIN CERTIFICATE-----" />
              </div>
              <div class="space-y-1.5">
                <Label>私钥 PEM</Label>
                <textarea v-model="certForm.key" rows="9" required class="min-h-44 w-full rounded-md border border-neutral-300 bg-white p-2.5 font-mono text-xs outline-none focus:border-neutral-500 dark:border-neutral-700 dark:bg-neutral-950" placeholder="-----BEGIN PRIVATE KEY-----" />
              </div>
              <div class="lg:col-span-2 flex justify-end">
                <Button type="submit" :disabled="busy">上传并热加载</Button>
              </div>
            </form>
          </div>
        </div>
      </template>

      <template v-if="tab === 'settings' && settings">
        <div class="rounded-2xl border border-neutral-200/90 bg-white p-4 shadow-sm sm:p-6 dark:border-neutral-800 dark:bg-neutral-900">
          <div class="flex items-start justify-between gap-3">
            <div class="min-w-0">
              <h2 class="text-lg font-semibold">系统设置</h2>
              <p class="mt-1 text-xs text-neutral-500">修订 {{ settings.revision }} · 已应用 {{ settings.applied_revision }} · {{ settings.status }}</p>
            </div>
            <div class="flex shrink-0 items-center gap-2">
              <label for="settings-source" class="hidden text-xs text-neutral-500 sm:inline">来源</label>
              <select id="settings-source" v-model="settingSourceFilter" class="h-9 max-w-[10.5rem] rounded-md border border-neutral-300 bg-white px-2 text-sm dark:border-neutral-700 dark:bg-neutral-900 sm:max-w-none">
                <option value="">全部来源</option>
                <option v-for="item in settingSourceOptions" :key="item.source" :value="item.source">{{ item.source }}（{{ item.count }}）</option>
              </select>
              <span class="hidden text-xs text-neutral-500 lg:inline">显示 {{ filteredSettingRows.length }} / {{ effectiveRows.length }} 项</span>
            </div>
          </div>
          <div class="mt-4 hidden overflow-x-auto md:block">
            <table class="w-full text-left text-sm">
              <thead class="text-xs text-neutral-500">
                <tr class="border-b border-neutral-200 dark:border-neutral-800">
                  <th class="py-2 pr-3 font-medium">键</th>
                  <th class="py-2 pr-3 font-medium">有效值</th>
                  <th class="py-2 pr-3 font-medium">期望值</th>
                  <th class="py-2 pr-3 font-medium">来源</th>
                  <th class="py-2 text-right font-medium">操作</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="row in filteredSettingRows" :key="row.key" class="border-b border-neutral-100 transition-colors hover:bg-neutral-50 dark:border-neutral-900 dark:hover:bg-neutral-900/50">
                  <td class="py-2.5 pr-3 font-mono text-xs text-neutral-600 dark:text-neutral-300">{{ row.key }}</td>
                  <td class="max-w-60 break-all py-2.5 pr-3">{{ row.effective.secret ? (row.effective.configured ? "已配置" : "未配置") : JSON.stringify(row.effective.value) }}</td>
                  <td class="max-w-60 break-all py-2.5 pr-3 text-neutral-500">{{ row.desired ? JSON.stringify(row.desired.value) : "-" }}</td>
                  <td class="py-2.5 pr-3"><Badge tone="neutral">{{ row.effective.source }}</Badge></td>
                  <td class="py-2.5 text-right"><Button size="sm" variant="ghost" @click="editSetting(row.key)">编辑</Button></td>
                </tr>
              </tbody>
            </table>
          </div>
          <div class="mt-4 space-y-3 md:hidden">
            <div v-for="row in filteredSettingRows" :key="row.key" class="rounded-xl border border-neutral-200 p-3 dark:border-neutral-800">
              <div class="flex items-start justify-between gap-2">
                <code class="min-w-0 break-all font-mono text-xs text-neutral-600 dark:text-neutral-300">{{ row.key }}</code>
                <Button size="sm" variant="ghost" class="shrink-0" @click="editSetting(row.key)">编辑</Button>
              </div>
              <dl class="mt-2 grid grid-cols-2 gap-2 text-xs">
                <div><dt class="text-neutral-500">有效值</dt><dd class="mt-0.5 break-all">{{ row.effective.secret ? (row.effective.configured ? "已配置" : "未配置") : JSON.stringify(row.effective.value) }}</dd></div>
                <div><dt class="text-neutral-500">期望值</dt><dd class="mt-0.5 break-all">{{ row.desired ? JSON.stringify(row.desired.value) : "-" }}</dd></div>
                <div class="col-span-2"><dt class="text-neutral-500">来源</dt><dd class="mt-1"><Badge tone="neutral">{{ row.effective.source }}</Badge></dd></div>
              </dl>
            </div>
          </div>
        </div>

        <div class="rounded-2xl border border-neutral-200/90 bg-white p-4 text-sm shadow-sm sm:p-6 dark:border-neutral-800 dark:bg-neutral-900">
          <div class="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h2 class="text-lg font-semibold">数据库备份</h2>
              <p class="mt-1 text-xs leading-5 text-neutral-500">生成与当前 SQLite 数据库一致的快照，保存在数据库同目录的 <code class="rounded bg-neutral-100 px-1 dark:bg-neutral-800">backups/</code> 下。建议在升级、迁移前手动备份。</p>
            </div>
            <Button size="sm" :disabled="busy" @click="createBackup">立即生成备份</Button>
          </div>
          <ul class="mt-4 divide-y divide-neutral-100 dark:divide-neutral-800">
            <li v-for="b in backups" :key="b.name" class="flex flex-wrap items-center justify-between gap-3 py-2.5">
              <div class="min-w-0">
                <p class="truncate font-mono text-xs">{{ b.name }}</p>
                <p class="mt-0.5 text-[11px] text-neutral-500">{{ b.created_at ? new Date(b.created_at).toLocaleString() : "时间未知" }}</p>
              </div>
              <div class="flex items-center gap-3">
                <span class="text-xs text-neutral-500">{{ formatBytes(b.size) }}</span>
                <a :href="`/api/admin/backups/${encodeURIComponent(b.name)}`" class="inline-flex h-8 items-center gap-1 rounded-lg border border-neutral-300 px-2.5 text-xs text-neutral-600 hover:bg-neutral-100 dark:border-neutral-700 dark:text-neutral-300 dark:hover:bg-neutral-800">
                  <Download class="h-3.5 w-3.5" /> 下载
                </a>
              </div>
            </li>
            <li v-if="!backups.length" class="py-3 text-neutral-500">暂无备份。</li>
          </ul>
          <div v-if="pendingRestore" class="mt-3 rounded-lg border border-amber-200 bg-amber-50 px-3 py-2 text-xs text-amber-800 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-200">
            已排队恢复 <code class="font-mono">{{ pendingRestore }}</code>，重启服务后生效。
          </div>
          <div class="mt-5 border-t border-neutral-200 pt-4 dark:border-neutral-800">
            <h3 class="text-sm font-semibold">导入备份（恢复）</h3>
            <p class="mt-1 text-xs leading-5 text-neutral-500">
              上传 PureTun 的 .db 备份。服务端会先校验完整性、迁移记录和 APP_SECRET_KEY；校验通过后排队，
              <strong>重启服务时离线替换数据库</strong>。当前运行中的服务不会立即替换。
            </p>
            <div class="mt-3 flex flex-wrap items-center gap-2">
              <input
                ref="restoreInput"
                type="file"
                accept=".db"
                class="max-w-full text-xs text-neutral-500 file:mr-2 file:rounded-lg file:border-0 file:bg-neutral-100 file:px-3 file:py-2 file:text-xs file:font-medium file:text-neutral-700 hover:file:bg-neutral-200 dark:file:bg-neutral-800 dark:file:text-neutral-200"
                @change="onRestoreFile"
              />
              <Button variant="outline" :disabled="!restoreFile || restoreBusy" @click="uploadRestore">
                {{ restoreBusy ? "校验中…" : "导入备份" }}
              </Button>
            </div>
          </div>
        </div>
      </template>

      <template v-if="tab === 'audit'">
        <div class="rounded-2xl border border-neutral-200/90 bg-white p-4 shadow-sm sm:p-6 dark:border-neutral-800 dark:bg-neutral-900">
          <form class="flex flex-wrap items-end gap-2" @submit.prevent="loadAudit(1)">
            <div class="space-y-1"><Label>操作者</Label><Input v-model="auditFilter.actor" placeholder="root" /></div>
            <div class="space-y-1"><Label>动作</Label><Input v-model="auditFilter.action" placeholder="user.update" /></div>
            <Button type="submit" variant="outline">筛选</Button>
          </form>
          <div class="mt-4 flex flex-wrap items-center gap-2">
            <label for="settings-source" class="text-xs text-neutral-500">来源</label>
            <select id="settings-source" v-model="settingSourceFilter" class="h-9 rounded-md border border-neutral-300 bg-white px-2 text-sm dark:border-neutral-700 dark:bg-neutral-900">
              <option value="">全部来源</option>
              <option v-for="item in settingSourceOptions" :key="item.source" :value="item.source">{{ item.source }}（{{ item.count }}）</option>
            </select>
            <span class="text-xs text-neutral-500">显示 {{ filteredSettingRows.length }} / {{ effectiveRows.length }} 项</span>
          </div>
          <div class="mt-4 hidden overflow-x-auto md:block">
            <table class="w-full text-left text-sm">
              <thead class="text-xs text-neutral-500">
                <tr class="border-b border-neutral-200 dark:border-neutral-800">
                  <th class="py-2 pr-3 font-medium">时间</th>
                  <th class="py-2 pr-3 font-medium">操作者</th>
                  <th class="py-2 pr-3 font-medium">动作</th>
                  <th class="py-2 pr-3 font-medium">目标</th>
                  <th class="py-2 font-medium">结果</th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="a in audit" :key="a.id" class="border-b border-neutral-100 transition-colors hover:bg-neutral-50 dark:border-neutral-900 dark:hover:bg-neutral-900/50">
                  <td class="py-2.5 pr-3 text-xs text-neutral-500">{{ new Date(a.at).toLocaleString() }}</td>
                  <td class="py-2.5 pr-3">{{ a.actor }}</td>
                  <td class="py-2.5 pr-3 font-mono text-xs">{{ a.action }}</td>
                  <td class="py-2.5 pr-3 text-xs">{{ a.target_type }}:{{ a.target_id }}</td>
                  <td class="py-2.5"><Badge :tone="a.outcome === 'success' ? 'success' : 'danger'">{{ a.outcome }}</Badge></td>
                </tr>
              </tbody>
            </table>
          </div>
          <div class="mt-4 space-y-3 md:hidden">
            <div v-for="a in audit" :key="a.id" class="rounded-xl border border-neutral-200 p-3 dark:border-neutral-800">
              <div class="flex items-center justify-between gap-2">
                <span class="text-xs text-neutral-500">{{ new Date(a.at).toLocaleString() }}</span>
                <Badge :tone="a.outcome === 'success' ? 'success' : 'danger'">{{ a.outcome }}</Badge>
              </div>
              <p class="mt-2 text-sm">{{ a.actor }} <span class="font-mono text-xs text-neutral-500">{{ a.action }}</span></p>
              <p class="mt-1 text-xs text-neutral-500">{{ a.target_type }}:{{ a.target_id }}</p>
            </div>
          </div>
          <div class="mt-4 flex flex-wrap items-center justify-between gap-2">
            <p class="text-xs text-neutral-500">共 {{ auditTotal }} 条 · 第 {{ auditPage }} / {{ auditPages }} 页</p>
            <div class="flex items-center gap-2">
              <Button size="sm" variant="outline" :disabled="auditPage <= 1" @click="loadAudit(auditPage - 1)">上一页</Button>
              <Button size="sm" variant="outline" :disabled="auditPage >= auditPages" @click="loadAudit(auditPage + 1)">下一页</Button>
            </div>
          </div>
        </div>
      </template>
    </main>

    <!-- 用户编辑抽屉 -->
    <div v-if="editorUser" class="fixed inset-0 z-50 flex justify-end bg-black/40">
      <div class="h-full w-full max-w-lg overflow-y-auto border-l border-neutral-200 bg-white shadow-2xl dark:border-neutral-800 dark:bg-neutral-900">
        <div class="sticky top-0 z-10 flex items-center justify-between gap-3 border-b border-neutral-200 bg-white/95 px-6 py-4 backdrop-blur dark:border-neutral-800 dark:bg-neutral-900/95">
          <div class="min-w-0">
            <h2 class="truncate text-base font-semibold">编辑用户</h2>
            <p class="mt-0.5 truncate text-xs text-neutral-500">{{ editorUser.Username }} · {{ editorUser.Role === "admin" ? "管理员" : "用户" }}</p>
          </div>
          <Button variant="ghost" size="sm" @click="editorUser = null">关闭</Button>
        </div>

        <div class="space-y-4 p-6 text-sm">
          <section class="rounded-xl border border-neutral-200 p-4 dark:border-neutral-800">
            <h3 class="text-xs font-semibold uppercase tracking-wide text-neutral-500">账户</h3>
            <div class="mt-3 flex items-center justify-between gap-4">
              <div>
                <p class="font-medium">启用账户</p>
                <p class="mt-0.5 text-xs text-neutral-500">停用会断开现有连接，并阻止新的 SSH/Web 登录。</p>
              </div>
              <Switch v-model="userForm.enabled" label="启用账户" />
            </div>
            <div class="mt-4 grid gap-3 sm:grid-cols-2">
              <div class="space-y-1.5"><Label>子域前缀</Label><Input v-model="userForm.prefix" placeholder="alice" /><p class="text-[11px] text-neutral-500">HTTP 子域需等于前缀或以“前缀-”开头。</p></div>
              <div class="space-y-1.5"><Label>账户有效期</Label><input v-model="userForm.expiry" type="date" class="h-9 w-full rounded-md border border-neutral-300 bg-white px-2 text-sm dark:border-neutral-700 dark:bg-neutral-900" /><p class="text-[11px] text-neutral-500">留空表示不限，当天 23:59 到期。</p></div>
            </div>
            <div class="mt-3 space-y-1.5"><Label>重置密码（留空不改）</Label><Input v-model="userForm.password" type="password" autocomplete="new-password" /></div>
          </section>

          <section class="rounded-xl border border-neutral-200 p-4 dark:border-neutral-800">
            <h3 class="text-xs font-semibold uppercase tracking-wide text-neutral-500">访问权限</h3>
            <div class="mt-3 grid gap-2 sm:grid-cols-2">
              <div class="flex items-center justify-between gap-3 rounded-lg border border-neutral-200 p-3 dark:border-neutral-800">
                <span><span class="block font-medium">HTTP 映射</span><span class="block text-xs text-neutral-500">允许创建 HTTP 端口映射</span></span>
                <Switch v-model="userForm.allowHTTP" label="允许 HTTP 映射" />
              </div>
              <div class="flex items-center justify-between gap-3 rounded-lg border border-neutral-200 p-3 dark:border-neutral-800">
                <span><span class="block font-medium">TCP 映射</span><span class="block text-xs text-neutral-500">允许 TCP 与公网端口</span></span>
                <Switch v-model="userForm.allowTCP" label="允许 TCP 映射" />
              </div>
              <div class="flex items-center justify-between gap-3 rounded-lg border border-neutral-200 p-3 dark:border-neutral-800 sm:col-span-2">
                <span><span class="block font-medium">出站代理</span><span class="block text-xs text-neutral-500">允许 ssh -D 动态转发</span></span>
                <Switch v-model="userForm.allowEgress" label="允许出站代理" />
              </div>
            </div>
            <div class="mt-3 space-y-1.5"><Label>允许端口（逗号分隔）</Label><Input v-model="userForm.allowedPorts" placeholder="41000, 41001" /><p class="text-[11px] text-neutral-500">留空表示不限制固定端口。</p></div>
          </section>

          <section class="rounded-xl border border-neutral-200 p-4 dark:border-neutral-800">
            <h3 class="text-xs font-semibold uppercase tracking-wide text-neutral-500">配额与连接</h3>
            <div class="mt-3 grid gap-3 sm:grid-cols-2">
              <div class="space-y-1.5"><Label>最大连接</Label><Input v-model.number="userForm.maxConnections" type="number" min="1" placeholder="默认" /></div>
              <div class="space-y-1.5"><Label>最大映射</Label><Input v-model.number="userForm.maxMappings" type="number" min="1" placeholder="默认" /></div>
              <div class="space-y-1.5 sm:col-span-2">
                <Label>连接时长</Label>
                <div class="flex gap-2">
                  <Input v-model.number="userForm.durationValue" type="number" min="0" class="flex-1" />
                  <select v-model="userForm.durationUnit" class="h-9 rounded-md border border-neutral-300 bg-white px-2 text-sm dark:border-neutral-700 dark:bg-neutral-900">
                    <option v-for="u in units" :key="u.value" :value="u.value">{{ u.label }}</option>
                  </select>
                </div>
                <p class="text-[11px] text-neutral-500">新建立连接时使用；填 0 表示继承全局默认。</p>
              </div>
            </div>
          </section>

          <div class="flex flex-wrap gap-2 pt-1">
            <Button :disabled="busy" @click="saveUser">保存</Button>
            <Button variant="outline" @click="resetUserQuotas">恢复默认配额</Button>
            <Button variant="outline" @click="resetTOTP(editorUser!)">重置 TOTP</Button>
          </div>
        </div>
      </div>
    </div>

    <!-- 连接时长 -->
    <div v-if="durationTarget" class="fixed inset-0 z-50 flex items-center justify-center bg-black/40 p-4">
      <div class="w-full max-w-sm rounded-2xl border border-neutral-200/90 bg-white p-4 shadow-sm sm:p-6 dark:border-neutral-800 dark:bg-neutral-900">
        <h2 class="text-lg font-semibold">调整连接时长</h2>
        <p class="mt-1 text-xs text-neutral-500">{{ durationTarget.username }} · {{ durationTarget.id.slice(0, 8) }}</p>
        <div class="mt-3 flex gap-2"><Input v-model.number="durationForm.value" type="number" min="1" class="flex-1" /><select v-model="durationForm.unit" class="h-9 rounded-md border border-neutral-300 bg-white px-2 text-sm dark:border-neutral-700 dark:bg-neutral-900"><option v-for="u in units" :key="u.value" :value="u.value">{{ u.label }}</option></select></div>
        <div class="mt-3 flex justify-end gap-2"><Button variant="outline" @click="durationTarget = null">取消</Button><Button variant="outline" @click="adjustConnection(false)">缩短</Button><Button @click="adjustConnection(true)">延长</Button></div>
      </div>
    </div>
  </div>
</template>
