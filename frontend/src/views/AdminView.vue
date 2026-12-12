<script setup lang="ts">
import { computed, onMounted, reactive, ref } from "vue"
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
import Button from "@/components/ui/Button.vue"
import Input from "@/components/ui/Input.vue"
import Label from "@/components/ui/Label.vue"
import Card from "@/components/ui/Card.vue"
import Alert from "@/components/ui/Alert.vue"
import Badge from "@/components/ui/Badge.vue"

type Tab = "overview" | "users" | "mappings" | "connections" | "settings" | "audit"
const tab = ref<Tab>("overview")
const tabs: { id: Tab; label: string }[] = [
  { id: "overview", label: "概览" },
  { id: "users", label: "用户" },
  { id: "mappings", label: "映射" },
  { id: "connections", label: "连接" },
  { id: "settings", label: "系统设置" },
  { id: "audit", label: "安全审计" },
]

const error = ref("")
const notice = ref("")
function report(err: unknown, fallback = "操作失败") {
  error.value = err instanceof ApiError ? err.message : fallback
}
function clear() {
  error.value = ""
  notice.value = ""
}

const overview = ref<AdminOverview | null>(null)
const users = ref<AdminUser[]>([])
const mappings = ref<MappingCard[]>([])
const connections = ref<AdminConnection[]>([])
const settings = ref<SettingsView | null>(null)
const audit = ref<AuditLog[]>([])
const backups = ref<BackupInfo[]>([])
const certs = ref<CertInfo[]>([])
const auditFilter = reactive({ actor: "", action: "" })
const createForm = reactive({ username: "", password: "" })
const busy = ref(false)

async function loadOverview() {
  overview.value = await api.get<AdminOverview>("/api/admin/overview")
  certs.value = overview.value.certs ?? []
}
async function loadUsers() {
  const resp = await api.get<{ users: AdminUser[] }>("/api/admin/users")
  users.value = resp.users ?? []
}
async function loadMappings() {
  const resp = await api.get<{ mappings: MappingCard[] }>("/api/admin/mappings")
  mappings.value = resp.mappings ?? []
}
async function loadConnections() {
  const resp = await api.get<{ connections: AdminConnection[] }>("/api/admin/connections")
  connections.value = resp.connections ?? []
}
async function loadSettings() {
  settings.value = await api.get<SettingsView>("/api/admin/settings")
  const resp = await api.get<{ backups: BackupInfo[] }>("/api/admin/backups")
  backups.value = resp.backups ?? []
}
async function loadAudit() {
  const params = new URLSearchParams()
  if (auditFilter.actor) params.set("actor", auditFilter.actor)
  if (auditFilter.action) params.set("action", auditFilter.action)
  const resp = await api.get<{ audit: AuditLog[] }>(`/api/admin/audit?${params.toString()}`)
  audit.value = resp.audit ?? []
}

async function loadTab() {
  clear()
  try {
    if (tab.value === "overview") await loadOverview()
    if (tab.value === "users") await loadUsers()
    if (tab.value === "mappings") await loadMappings()
    if (tab.value === "connections") await loadConnections()
    if (tab.value === "settings") await loadSettings()
    if (tab.value === "audit") await loadAudit()
  } catch (err) {
    report(err, "读取管理数据失败")
  }
}

function switchTab(next: Tab) {
  tab.value = next
  void loadTab()
}

async function createUser() {
  clear()
  busy.value = true
  try {
    await api.post("/api/admin/users", { Username: createForm.username.trim(), Password: createForm.password })
    createForm.username = ""
    createForm.password = ""
    notice.value = "用户已创建。"
    await loadUsers()
  } catch (err) {
    report(err, "创建用户失败")
  } finally {
    busy.value = false
  }
}

async function toggleUser(user: AdminUser) {
  clear()
  try {
    await api.patch(`/api/admin/users/${encodeURIComponent(user.Username)}`, { enabled: !(user.Enabled ?? true) })
    await loadUsers()
  } catch (err) {
    report(err, "更新用户失败")
  }
}

async function resetTOTP(user: AdminUser) {
  if (!window.confirm(`清除 ${user.Username} 的两步验证与恢复码？`)) return
  clear()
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
  clear()
  try {
    await api.del(`/api/admin/users/${encodeURIComponent(user.Username)}`)
    await loadUsers()
  } catch (err) {
    report(err, "删除用户失败")
  }
}

async function toggleMapping(m: MappingCard) {
  clear()
  try {
    await api.post(`/api/admin/mappings/${m.id}/${m.enabled ? "disable" : "enable"}`)
    await loadMappings()
  } catch (err) {
    report(err, "更新映射失败")
  }
}

async function deleteMapping(m: MappingCard) {
  if (!window.confirm(`删除映射 ${m.name}？`)) return
  clear()
  try {
    await api.del(`/api/admin/mappings/${m.id}`)
    await loadMappings()
  } catch (err) {
    report(err, "删除映射失败")
  }
}

async function kickConnection(c: AdminConnection) {
  if (!window.confirm(`断开 ${c.username} 的连接 ${c.id.slice(0, 8)}？`)) return
  clear()
  try {
    await api.del(`/api/admin/connections/${c.id}`)
    await loadConnections()
  } catch (err) {
    report(err, "断开连接失败")
  }
}

async function adjustConnection(c: AdminConnection, extend: boolean) {
  const duration = window.prompt(`${extend ? "延长" : "缩短"}多少时长？（如 30m、1h）`, "30m")
  if (!duration) return
  clear()
  try {
    await api.post(`/api/admin/connections/${c.id}/${extend ? "extend" : "shrink"}`, { duration })
    await loadConnections()
  } catch (err) {
    report(err, "调整连接失败")
  }
}

async function editSetting(key: string) {
  const current = settings.value
  if (!current) return
  const existing = current.desired?.[key]
  const value = window.prompt(`设置 ${key}（留空表示删除覆盖，恢复下层值）`, existing?.value ? String(existing.value) : "")
  if (value === null) return
  clear()
  try {
    await api.patch(`/api/admin/settings/${encodeURIComponent(key)}`, {
      revision: current.revision,
      ...(value === "" ? { unset: true } : { value }),
    })
    notice.value = "设置已保存；可热生效的项立即生效，其余按状态提示重启。"
    await loadSettings()
  } catch (err) {
    report(err, "保存设置失败")
  }
}

async function reloadCerts() {
  clear()
  try {
    await api.post("/api/admin/certs/reload")
    notice.value = "证书已重新加载。"
    await loadSettings()
  } catch (err) {
    report(err, "证书加载失败（已保留旧证书）")
  }
}

async function createBackup() {
  clear()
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
  let value = n
  let i = 0
  while (value >= 1024 && i < units.length - 1) {
    value /= 1024
    i++
  }
  return `${value.toFixed(i === 0 ? 0 : 1)} ${units[i]}`
}

const effectiveRows = computed(() => {
  const s = settings.value
  if (!s?.effective) return []
  return Object.entries(s.effective).map(([key, value]) => ({
    key,
    effective: value,
    desired: s.desired?.[key],
  }))
})

onMounted(loadTab)
</script>

<template>
  <div class="space-y-5">
    <div>
      <h1 class="text-2xl font-semibold">管理后台</h1>
      <p class="mt-1 text-sm text-neutral-500">用户、映射、连接、系统设置与安全审计。管理员不自动获得用户私有服务的访问权限。</p>
    </div>

    <div class="flex flex-wrap gap-2 border-b border-neutral-200 pb-2 dark:border-neutral-800">
      <Button v-for="t in tabs" :key="t.id" size="sm" :variant="tab === t.id ? 'default' : 'ghost'" @click="switchTab(t.id)">{{ t.label }}</Button>
    </div>

    <Alert v-if="error" tone="error">{{ error }}</Alert>
    <Alert v-if="notice" tone="success">{{ notice }}</Alert>

    <template v-if="tab === 'overview' && overview">
      <div class="grid gap-4 md:grid-cols-4">
        <Card><p class="text-sm text-neutral-500">在线用户</p><p class="mt-2 text-3xl font-semibold">{{ overview.users_online }}</p><p class="text-xs text-neutral-500">共 {{ overview.users_total }} 个用户</p></Card>
        <Card><p class="text-sm text-neutral-500">在线连接</p><p class="mt-2 text-3xl font-semibold">{{ overview.connections_online }}</p></Card>
        <Card><p class="text-sm text-neutral-500">在线映射</p><p class="mt-2 text-3xl font-semibold">{{ overview.mappings_online }}</p><p class="text-xs text-neutral-500">共 {{ overview.mappings_total }} 个映射</p></Card>
        <Card><p class="text-sm text-neutral-500">版本</p><p class="mt-2 text-lg font-semibold">{{ overview.version }}</p><p class="text-xs text-neutral-500">构建于 {{ overview.build_time }}</p></Card>
      </div>
      <div class="grid gap-4 md:grid-cols-2">
        <Card>
          <h2 class="text-base font-semibold">近 7 天 Top 用户</h2>
          <ul class="mt-3 space-y-2 text-sm">
            <li v-for="u in overview.top_users" :key="u.username" class="flex justify-between">
              <span>{{ u.username }}</span>
              <span class="font-mono text-xs text-neutral-500">↓{{ formatBytes(u.bytes_in) }} ↑{{ formatBytes(u.bytes_out) }}</span>
            </li>
            <li v-if="!overview.top_users.length" class="text-neutral-500">暂无流量汇总（按周期聚合）。</li>
          </ul>
          <p class="mt-3 text-xs text-neutral-500">统计每 {{ overview.refresh_seconds }} 秒刷新；流量按周期汇总，异常退出可能丢失最后一个窗口。</p>
        </Card>
        <Card>
          <h2 class="text-base font-semibold">证书</h2>
          <ul class="mt-3 space-y-2 text-sm">
            <li v-for="c in overview.certs" :key="c.subject" class="flex justify-between gap-2">
              <span class="truncate">{{ c.dns_names?.join(", ") || c.subject }}</span>
              <span class="shrink-0 text-xs text-neutral-500">{{ new Date(c.not_after).toLocaleDateString() }}</span>
            </li>
            <li v-if="!overview.certs.length" class="text-neutral-500">未加载证书。</li>
          </ul>
          <RouterLink to="/admin" class="mt-3 inline-block text-xs underline" @click="switchTab('settings')">前往设置管理证书</RouterLink>
        </Card>
      </div>
    </template>

    <template v-if="tab === 'users'">
      <Card>
        <h2 class="text-base font-semibold">新建用户</h2>
        <form class="mt-3 grid gap-3 md:grid-cols-3" @submit.prevent="createUser">
          <div class="space-y-1.5"><Label>用户名</Label><Input v-model="createForm.username" required /></div>
          <div class="space-y-1.5"><Label>初始密码（12+ 字节）</Label><Input v-model="createForm.password" type="password" required /></div>
          <div class="flex items-end"><Button type="submit" :disabled="busy">创建</Button></div>
        </form>
      </Card>
      <Card class="overflow-x-auto">
        <table class="w-full text-left text-sm">
          <thead class="text-xs text-neutral-500">
            <tr class="border-b border-neutral-200 dark:border-neutral-800"><th class="py-2">用户</th><th>角色</th><th>状态</th><th>连接</th><th>映射</th><th>两步验证</th><th>操作</th></tr>
          </thead>
          <tbody>
            <tr v-for="u in users" :key="u.Username" class="border-b border-neutral-100 dark:border-neutral-900">
              <td class="py-2 font-medium">{{ u.Username }}</td>
              <td>{{ u.Role === "admin" ? "管理员" : "用户" }}</td>
              <td><Badge :tone="u.Enabled ?? true ? 'success' : 'danger'">{{ u.Enabled ?? true ? "启用" : "停用" }}</Badge></td>
              <td>{{ u.online_connections }}</td>
              <td>{{ u.mapping_count }}</td>
              <td>{{ u.TOTPEnabled ? "已启用" : "未启用" }}</td>
              <td class="flex flex-wrap gap-1 py-2">
                <Button size="sm" variant="outline" @click="toggleUser(u)">{{ u.Enabled ?? true ? "停用" : "启用" }}</Button>
                <Button size="sm" variant="outline" @click="resetTOTP(u)">重置 TOTP</Button>
                <Button size="sm" variant="destructive" @click="deleteUser(u)">删除</Button>
              </td>
            </tr>
          </tbody>
        </table>
      </Card>
    </template>

    <template v-if="tab === 'mappings'">
      <Card class="overflow-x-auto">
        <table class="w-full text-left text-sm">
          <thead class="text-xs text-neutral-500"><tr class="border-b border-neutral-200 dark:border-neutral-800"><th class="py-2">映射</th><th>所有者</th><th>协议</th><th>目标</th><th>访问</th><th>状态</th><th>操作</th></tr></thead>
          <tbody>
            <tr v-for="m in mappings" :key="m.id" class="border-b border-neutral-100 dark:border-neutral-900">
              <td class="py-2">{{ m.name }}</td>
              <td>{{ m.username }}</td>
              <td>{{ m.protocol.toUpperCase() }}</td>
              <td>{{ m.target_host }}:{{ m.target_port }}</td>
              <td class="font-mono text-xs">{{ m.url || m.public_address || "Web-only" }}</td>
              <td><Badge :tone="!m.enabled ? 'danger' : m.online ? 'success' : 'warning'">{{ !m.enabled ? "停用" : m.online ? "在线" : "离线" }}</Badge></td>
              <td class="flex flex-wrap gap-1 py-2">
                <Button size="sm" variant="outline" @click="toggleMapping(m)">{{ m.enabled ? "停用" : "启用" }}</Button>
                <Button size="sm" variant="destructive" @click="deleteMapping(m)">删除</Button>
              </td>
            </tr>
          </tbody>
        </table>
      </Card>
    </template>

    <template v-if="tab === 'connections'">
      <Card class="overflow-x-auto">
        <table class="w-full text-left text-sm">
          <thead class="text-xs text-neutral-500"><tr class="border-b border-neutral-200 dark:border-neutral-800"><th class="py-2">连接</th><th>用户</th><th>来源</th><th>开始</th><th>到期</th><th>绑定</th><th>操作</th></tr></thead>
          <tbody>
            <tr v-for="c in connections" :key="c.id" class="border-b border-neutral-100 dark:border-neutral-900">
              <td class="py-2 font-mono text-xs">{{ c.id.slice(0, 8) }}</td>
              <td>{{ c.username }}</td>
              <td class="text-xs">{{ c.remote_addr }}</td>
              <td class="text-xs">{{ new Date(c.started_at).toLocaleString() }}</td>
              <td class="text-xs">{{ c.expires_at && c.expires_at !== "0001-01-01T00:00:00Z" ? new Date(c.expires_at).toLocaleString() : "不限" }}</td>
              <td>{{ c.bindings?.length ?? 0 }}</td>
              <td class="flex flex-wrap gap-1 py-2">
                <Button size="sm" variant="outline" @click="adjustConnection(c, true)">续期</Button>
                <Button size="sm" variant="outline" @click="adjustConnection(c, false)">缩短</Button>
                <Button size="sm" variant="destructive" @click="kickConnection(c)">踢出</Button>
              </td>
            </tr>
          </tbody>
        </table>
      </Card>
    </template>

    <template v-if="tab === 'settings' && settings">
      <Card>
        <h2 class="text-base font-semibold">系统设置</h2>
        <p class="mt-1 text-sm text-neutral-500">
          修订 {{ settings.revision }} · 已应用 {{ settings.applied_revision }} · 状态
          <Badge :tone="settings.status === 'applied' ? 'success' : settings.status === 'failed' ? 'danger' : 'warning'">{{ settings.status }}</Badge>
        </p>
        <p class="mt-1 text-xs text-neutral-500">可热生效的项立即生效；其他项保存后重启应用。点击“编辑”修改或删除覆盖。</p>
        <div class="mt-3 max-h-96 overflow-auto">
          <table class="w-full text-left text-xs">
            <thead class="text-neutral-500"><tr class="border-b border-neutral-200 dark:border-neutral-800"><th class="py-1">键</th><th>有效值</th><th>来源</th><th>期望</th><th></th></tr></thead>
            <tbody>
              <tr v-for="row in effectiveRows" :key="row.key" class="border-b border-neutral-100 dark:border-neutral-900">
                <td class="py-1 font-mono">{{ row.key }}</td>
                <td class="max-w-64 break-all">{{ row.effective.secret ? (row.effective.configured ? "已配置" : "未配置") : JSON.stringify(row.effective.value) }}</td>
                <td>{{ row.effective.source }}</td>
                <td class="break-all text-neutral-500">{{ row.desired ? JSON.stringify(row.desired.value) : "-" }}</td>
                <td><Button size="sm" variant="ghost" @click="editSetting(row.key)">编辑</Button></td>
              </tr>
            </tbody>
          </table>
        </div>
      </Card>
      <div class="grid gap-4 md:grid-cols-2">
        <Card>
          <div class="flex items-center justify-between"><h2 class="text-base font-semibold">证书</h2><Button size="sm" variant="outline" @click="reloadCerts">热加载</Button></div>
          <ul class="mt-3 space-y-1 text-sm">
            <li v-for="c in certs" :key="c.subject" class="flex justify-between gap-2">
              <span class="truncate">{{ c.dns_names?.join(", ") || c.subject }}</span>
              <span class="text-xs text-neutral-500">{{ new Date(c.not_after).toLocaleDateString() }}</span>
            </li>
            <li v-if="!certs.length" class="text-neutral-500">未加载证书（HTTP 开发实例可忽略）。</li>
          </ul>
        </Card>
        <Card>
          <div class="flex items-center justify-between"><h2 class="text-base font-semibold">数据库备份</h2><Button size="sm" variant="outline" @click="createBackup">立即备份</Button></div>
          <ul class="mt-3 space-y-1 text-sm">
            <li v-for="b in backups" :key="b.name" class="flex justify-between gap-2">
              <span class="truncate font-mono text-xs">{{ b.name }}</span>
              <span class="text-xs text-neutral-500">{{ formatBytes(b.size) }}</span>
            </li>
            <li v-if="!backups.length" class="text-neutral-500">暂无备份。恢复需停服后使用 CLI。</li>
          </ul>
        </Card>
      </div>
    </template>

    <template v-if="tab === 'audit'">
      <Card>
        <form class="flex flex-wrap items-end gap-2" @submit.prevent="loadAudit">
          <div class="space-y-1"><Label>操作者</Label><Input v-model="auditFilter.actor" placeholder="root" /></div>
          <div class="space-y-1"><Label>动作</Label><Input v-model="auditFilter.action" placeholder="user.create" /></div>
          <Button type="submit" variant="outline">筛选</Button>
        </form>
        <div class="mt-3 max-h-[32rem] overflow-auto">
          <table class="w-full text-left text-xs">
            <thead class="text-neutral-500"><tr class="border-b border-neutral-200 dark:border-neutral-800"><th class="py-1">时间</th><th>操作者</th><th>动作</th><th>目标</th><th>结果</th><th>来源</th></tr></thead>
            <tbody>
              <tr v-for="a in audit" :key="a.id" class="border-b border-neutral-100 dark:border-neutral-900">
                <td class="py-1">{{ new Date(a.at).toLocaleString() }}</td>
                <td>{{ a.actor }}</td>
                <td class="font-mono">{{ a.action }}</td>
                <td>{{ a.target_type }}:{{ a.target_id }}</td>
                <td><Badge :tone="a.outcome === 'success' ? 'success' : 'danger'">{{ a.outcome }}</Badge></td>
                <td>{{ a.ip }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </Card>
    </template>
  </div>
</template>
