<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from "vue"
import { api, ApiError, type MappingCard } from "@/lib/api"
import { state } from "@/lib/session"
import Button from "@/components/ui/Button.vue"
import Input from "@/components/ui/Input.vue"
import Label from "@/components/ui/Label.vue"
import Card from "@/components/ui/Card.vue"
import Alert from "@/components/ui/Alert.vue"
import Badge from "@/components/ui/Badge.vue"

const mappings = ref<MappingCard[]>([])
const loading = ref(false)
const saving = ref(false)
const error = ref("")
const notice = ref("")
const search = ref("")
const protocolFilter = ref("all")
const statusFilter = ref("all")
const editorOpen = ref(false)
const editingID = ref<string | null>(null)
const protocolTouched = ref(false)
const recommendation = ref("")

const form = reactive({
  name: "",
  group: "",
  protocol: "http" as MappingCard["protocol"],
  targetHost: "localhost",
  targetPort: 3000,
  subdomain: "",
  anonymous: false,
  tcpMode: "none" as MappingCard["tcp_mode"],
  tcpPort: 0,
  enabled: true,
})

const protocols = [
  { value: "http", label: "HTTP" },
  { value: "tcp", label: "TCP" },
  { value: "ssh", label: "SSH" },
  { value: "vnc", label: "VNC" },
  { value: "rdp", label: "RDP" },
]

function report(err: unknown, fallback = "操作失败") {
  error.value = err instanceof ApiError ? err.message : fallback
}

async function load() {
  loading.value = true
  try {
    const resp = await api.get<{ mappings: MappingCard[] }>("/api/mappings")
    mappings.value = resp.mappings ?? []
  } catch (err) {
    report(err, "读取映射失败")
  } finally {
    loading.value = false
  }
}

const filtered = computed(() => {
  const keyword = search.value.trim().toLowerCase()
  return mappings.value.filter((m) => {
    if (protocolFilter.value !== "all" && m.protocol !== protocolFilter.value) return false
    if (statusFilter.value === "online" && !(m.enabled && m.online)) return false
    if (statusFilter.value === "offline" && !(m.enabled && !m.online)) return false
    if (statusFilter.value === "disabled" && m.enabled) return false
    if (!keyword) return true
    return [m.name, m.group, m.id, m.subdomain ?? "", m.target_host, m.public_address ?? ""]
      .join(" ")
      .toLowerCase()
      .includes(keyword)
  })
})

const groups = computed(() => {
  const map = new Map<string, MappingCard[]>()
  for (const m of filtered.value) {
    const key = m.group || "未分组"
    if (!map.has(key)) map.set(key, [])
    map.get(key)!.push(m)
  }
  return [...map.entries()].map(([name, items]) => ({
    name,
    items: items.sort((a, b) => Number(b.enabled && b.online) - Number(a.enabled && a.online) || a.name.localeCompare(b.name)),
  }))
})

function formatBytes(n: number): string {
  if (!n) return "0 B"
  const units = ["B", "KiB", "MiB", "GiB"]
  let value = n
  let i = 0
  while (value >= 1024 && i < units.length - 1) {
    value /= 1024
    i++
  }
  return `${value.toFixed(value >= 10 || i === 0 ? 0 : 1)} ${units[i]}`
}

function statusOf(m: MappingCard) {
  if (!m.enabled) return { text: "停用", tone: "danger" as const }
  if (m.online) return { text: "在线", tone: "success" as const }
  return { text: "离线", tone: "warning" as const }
}

function accessText(m: MappingCard): string {
  if (m.protocol === "http") return m.url ?? "-"
  if (m.public_address) return m.public_address
  if (m.tcp_mode === "auto") return "随机端口（在线后可见）"
  return "仅 Web 入口"
}

watch(
  () => form.targetPort,
  (port) => {
    const map: Record<number, { protocol: MappingCard["protocol"]; label: string }> = {
      22: { protocol: "ssh", label: "SSH" },
      5900: { protocol: "vnc", label: "VNC" },
      3389: { protocol: "rdp", label: "RDP" },
    }
    const hit = map[Number(port)]
    recommendation.value = hit ? `目标端口 ${port} 通常对应 ${hit.label}，可修改类型。` : ""
    if (hit && !protocolTouched.value) form.protocol = hit.protocol
  },
)

watch(
  () => form.protocol,
  (protocol) => {
    if (protocol === "http") {
      form.tcpMode = "none"
    } else if (protocol === "tcp" && form.tcpMode === "none") {
      form.tcpMode = "auto"
    }
  },
)

function openCreate() {
  editingID.value = null
  protocolTouched.value = false
  recommendation.value = ""
  Object.assign(form, {
    name: "",
    group: "",
    protocol: "http",
    targetHost: "localhost",
    targetPort: 3000,
    subdomain: "",
    anonymous: false,
    tcpMode: "none",
    tcpPort: 0,
    enabled: true,
  })
  editorOpen.value = true
  error.value = ""
  notice.value = ""
}

function openEdit(m: MappingCard) {
  editingID.value = m.id
  protocolTouched.value = true
  recommendation.value = ""
  Object.assign(form, {
    name: m.name,
    group: m.group,
    protocol: m.protocol,
    targetHost: m.target_host,
    targetPort: m.target_port,
    subdomain: m.subdomain ?? "",
    anonymous: m.anonymous,
    tcpMode: m.tcp_mode,
    tcpPort: m.tcp_port ?? 0,
    enabled: m.enabled,
  })
  editorOpen.value = true
  error.value = ""
  notice.value = ""
}

function payload(): Record<string, unknown> {
  const base: Record<string, unknown> = {
    name: form.name.trim(),
    group: form.group.trim(),
    protocol: form.protocol,
    target_host: form.targetHost.trim(),
    target_port: Number(form.targetPort) || 0,
  }
  if (form.protocol === "http") {
    base.subdomain = form.subdomain.trim()
    base.anonymous = form.anonymous
    base.tcp_mode = "none"
  } else {
    base.tcp_mode = form.tcpMode
    base.tcp_port = form.tcpMode === "fixed" ? Number(form.tcpPort) || 0 : 0
  }
  if (editingID.value) base.enabled = form.enabled
  return base
}

async function save() {
  error.value = ""
  saving.value = true
  try {
    if (editingID.value) {
      const result = await api.patch<{ mapping: MappingCard; restart_required: boolean; reason?: string }>(
        `/api/mappings/${editingID.value}`,
        payload(),
      )
      notice.value = result.restart_required
        ? `已保存。${result.reason ?? "请重新执行客户端命令"}`
        : "映射已更新。"
    } else {
      await api.post<MappingCard>("/api/mappings", payload())
      notice.value = "映射已创建，复制命令到客户端建立隧道。"
    }
    editorOpen.value = false
    await load()
  } catch (err) {
    report(err, "保存映射失败")
  } finally {
    saving.value = false
  }
}

async function toggle(m: MappingCard) {
  error.value = ""
  try {
    const action = m.enabled ? "disable" : "enable"
    await api.post<MappingCard>(`/api/mappings/${m.id}/${action}`)
    await load()
  } catch (err) {
    report(err, "切换映射失败")
  }
}

async function remove(m: MappingCard) {
  if (!window.confirm(`删除映射「${m.name}」并释放子域/端口预约？`)) return
  error.value = ""
  try {
    await api.del(`/api/mappings/${m.id}`)
    await load()
  } catch (err) {
    report(err, "删除映射失败")
  }
}

async function copyCommand(m: MappingCard) {
  try {
    await navigator.clipboard.writeText(m.command)
    notice.value = "命令已复制。"
  } catch {
    const textarea = document.createElement("textarea")
    textarea.value = m.command
    document.body.appendChild(textarea)
    textarea.select()
    document.execCommand("copy")
    document.body.removeChild(textarea)
    notice.value = "命令已复制。"
  }
}

function openMapping(m: MappingCard) {
  if (m.url) window.open(m.url, "_blank", "noopener")
  else if (m.web_path) window.open(m.web_path, "_blank", "noopener")
}

onMounted(load)
</script>

<template>
  <div class="space-y-5">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-2xl font-semibold">映射</h1>
        <p class="mt-1 text-sm text-neutral-500">先创建映射，再把生成的命令交给客户端建立反向隧道。</p>
      </div>
      <Button @click="openCreate">新建映射</Button>
    </div>

    <Alert v-if="error" tone="error">{{ error }}</Alert>
    <Alert v-if="notice" tone="success">{{ notice }}</Alert>

    <div class="flex flex-wrap items-end gap-3">
      <div class="min-w-56 flex-1">
        <Label>搜索</Label>
        <Input v-model="search" placeholder="名称、子域、目标或 ID" />
      </div>
      <div>
        <Label>协议</Label>
        <select v-model="protocolFilter" class="h-9 rounded-md border border-neutral-300 bg-white px-2 text-sm dark:border-neutral-700 dark:bg-neutral-900">
          <option value="all">全部</option>
          <option v-for="p in protocols" :key="p.value" :value="p.value">{{ p.label }}</option>
        </select>
      </div>
      <div>
        <Label>状态</Label>
        <select v-model="statusFilter" class="h-9 rounded-md border border-neutral-300 bg-white px-2 text-sm dark:border-neutral-700 dark:bg-neutral-900">
          <option value="all">全部</option>
          <option value="online">在线</option>
          <option value="offline">离线</option>
          <option value="disabled">停用</option>
        </select>
      </div>
    </div>

    <div v-if="loading" class="text-sm text-neutral-500">加载中…</div>
    <div v-else-if="!filtered.length" class="rounded-xl border border-dashed border-neutral-300 p-8 text-center text-sm text-neutral-500 dark:border-neutral-700">
      没有匹配的映射。点击“新建映射”开始。
    </div>

    <section v-for="group in groups" :key="group.name" class="space-y-2">
      <h2 class="text-sm font-medium text-neutral-500">{{ group.name }}（{{ group.items.length }}）</h2>
      <Card class="divide-y divide-neutral-200 p-0 dark:divide-neutral-800">
        <article v-for="m in group.items" :key="m.id" class="flex flex-wrap items-start gap-3 p-4">
          <div class="min-w-0 flex-1 space-y-1">
            <div class="flex flex-wrap items-center gap-2">
              <span class="font-medium">{{ m.name }}</span>
              <Badge>{{ m.protocol.toUpperCase() }}</Badge>
              <Badge :tone="statusOf(m).tone">{{ statusOf(m).text }}</Badge>
              <Badge v-if="m.protocol === 'http' && m.anonymous" tone="warning">匿名可访问</Badge>
              <Badge v-if="m.protocol !== 'http' && m.tcp_mode === 'none'" tone="neutral">仅 Web</Badge>
            </div>
            <p class="text-xs text-neutral-500">
              目标 {{ m.target_host || "未声明" }}:{{ m.target_port || "-" }} · 流量 ↓{{ formatBytes(m.bytes_in) }} ↑{{ formatBytes(m.bytes_out) }}
            </p>
            <p class="break-all font-mono text-xs text-neutral-600 dark:text-neutral-300">{{ accessText(m) }}</p>
            <p class="break-all font-mono text-[11px] text-neutral-400">{{ m.command }}</p>
          </div>
          <div class="flex flex-wrap gap-2">
            <Button size="sm" variant="outline" @click="copyCommand(m)">复制命令</Button>
            <Button v-if="m.url || m.web_path" size="sm" variant="outline" @click="openMapping(m)">打开</Button>
            <Button size="sm" variant="outline" @click="openEdit(m)">编辑</Button>
            <Button size="sm" :variant="m.enabled ? 'secondary' : 'default'" @click="toggle(m)">
              {{ m.enabled ? "停用" : "启用" }}
            </Button>
            <Button size="sm" variant="destructive" @click="remove(m)">删除</Button>
          </div>
        </article>
      </Card>
    </section>

    <div v-if="editorOpen" class="fixed inset-0 z-50 flex items-start justify-center overflow-y-auto bg-black/40 p-4">
      <div class="mt-12 w-full max-w-xl rounded-xl border border-neutral-200 bg-white p-5 shadow-xl dark:border-neutral-800 dark:bg-neutral-900">
        <h2 class="text-lg font-semibold">{{ editingID ? "编辑映射" : "新建映射" }}</h2>
        <Alert v-if="error" tone="error" class="mt-3">{{ error }}</Alert>
        <form class="mt-4 space-y-3" @submit.prevent="save">
          <div class="grid gap-3 md:grid-cols-2">
            <div class="space-y-1.5">
              <Label>名称</Label>
              <Input v-model="form.name" required placeholder="web" />
            </div>
            <div class="space-y-1.5">
              <Label>分组</Label>
              <Input v-model="form.group" placeholder="设备或自定义组" />
            </div>
            <div class="space-y-1.5">
              <Label>类型</Label>
              <select
                v-model="form.protocol"
                class="h-9 w-full rounded-md border border-neutral-300 bg-white px-2 text-sm dark:border-neutral-700 dark:bg-neutral-900"
                @change="protocolTouched = true"
              >
                <option v-for="p in protocols" :key="p.value" :value="p.value">{{ p.label }}</option>
              </select>
            </div>
            <div class="space-y-1.5">
              <Label>目标主机</Label>
              <Input v-model="form.targetHost" placeholder="localhost" />
            </div>
            <div class="space-y-1.5">
              <Label>目标端口</Label>
              <Input v-model.number="form.targetPort" type="number" min="0" max="65535" />
            </div>
            <div v-if="form.protocol === 'http'" class="space-y-1.5">
              <Label>子域（留空自动生成）</Label>
              <Input v-model="form.subdomain" placeholder="alice" />
            </div>
            <template v-else>
              <div class="space-y-1.5">
                <Label>公网 TCP</Label>
                <select v-model="form.tcpMode" class="h-9 w-full rounded-md border border-neutral-300 bg-white px-2 text-sm dark:border-neutral-700 dark:bg-neutral-900">
                  <option v-if="form.protocol !== 'tcp'" value="none">仅 Web 入口</option>
                  <option value="auto">随机端口</option>
                  <option value="fixed">固定端口</option>
                </select>
              </div>
              <div v-if="form.tcpMode === 'fixed'" class="space-y-1.5">
                <Label>固定端口</Label>
                <Input v-model.number="form.tcpPort" type="number" min="1" max="65535" />
              </div>
            </template>
          </div>
          <p v-if="recommendation" class="text-xs text-neutral-500">{{ recommendation }}</p>
          <label v-if="form.protocol === 'http'" class="flex items-center gap-2 text-sm">
            <input v-model="form.anonymous" type="checkbox" />
            允许匿名访问（默认仅所有者可访问）
          </label>
          <label v-if="editingID" class="flex items-center gap-2 text-sm">
            <input v-model="form.enabled" type="checkbox" />
            启用映射
          </label>
          <p class="text-xs text-neutral-500">协议或公网端口变化会关闭在线绑定，需要重新执行客户端命令；声明目标只用于展示。</p>
          <div class="flex justify-end gap-2 pt-2">
            <Button variant="outline" @click="editorOpen = false">取消</Button>
            <Button type="submit" :disabled="saving">{{ saving ? "保存中…" : "保存" }}</Button>
          </div>
        </form>
      </div>
    </div>
  </div>
</template>
