<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from "vue"
import { Copy, Check } from "lucide-vue-next"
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
const commandOpen = ref(false)
const editingID = ref<string | null>(null)
const protocolTouched = ref(false)
const recommendation = ref("")
const selected = ref<Set<string>>(new Set())
const copied = ref("")

const form = reactive({
  name: "",
  group: "",
  protocol: "http" as MappingCard["protocol"],
  targetHost: "localhost",
  targetPort: 80,
  subdomain: "",
  anonymous: false,
  tcpPort: 0 as number | "",
  enabled: true,
})

const protocols = [
  { value: "http", label: "HTTP" },
  { value: "tcp", label: "TCP" },
  { value: "ssh", label: "SSH" },
  { value: "vnc", label: "VNC" },
  { value: "rdp", label: "RDP" },
]

const defaultPorts: Record<MappingCard["protocol"], number> = {
  http: 80,
  tcp: 0,
  ssh: 22,
  vnc: 5900,
  rdp: 3389,
}

const allowTCP = computed(() => state.me?.quotas.allow_tcp ?? false)
const allowedPorts = computed(() => state.me?.allowed_ports ?? [])
const tcpPortValue = computed(() => Number(form.tcpPort) || 0)

const tcpError = computed(() => {
  if (form.protocol !== "tcp") return ""
  if (!allowTCP.value) return "当前账号未获准公开原生 TCP，无法创建 TCP 映射。"
  if (tcpPortValue.value <= 0) return ""
  if (!allowedPorts.value.length) return "当前账号没有固定端口权限，请留空使用自动分配端口。"
  if (!allowedPorts.value.includes(tcpPortValue.value)) {
    return `端口 ${tcpPortValue.value} 不在允许列表（${allowedPorts.value.join("、")}）内。`
  }
  return ""
})

function report(err: unknown, fallback = "操作失败") {
  error.value = err instanceof ApiError ? err.message : fallback
}

async function load() {
  loading.value = true
  try {
    const resp = await api.get<{ mappings: MappingCard[] }>("/api/mappings")
    mappings.value = resp.mappings ?? []
    const ids = new Set(mappings.value.map((m) => m.id))
    selected.value = new Set([...selected.value].filter((id) => ids.has(id)))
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

const selectedMappings = computed(() => mappings.value.filter((m) => selected.value.has(m.id)))
const onlineCount = computed(() => mappings.value.filter((m) => m.enabled && m.online).length)
const allVisibleSelected = computed(() => filtered.value.length > 0 && filtered.value.every((m) => selected.value.has(m.id)))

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

function commandFor(list: MappingCard[]): string {
  if (!list.length) return ""
  const first = list[0]
  const forwards = list.map((m) => `-R ${m.id}:0:${m.target_host || "<目标主机>"}:${m.target_port || 0}`)
  return `ssh -T -p ${first.ssh_port} ${first.username}@${first.ssh_host} ${forwards.join(" ")}`
}

const combinedCommand = computed(() => commandFor(selectedMappings.value))

function isSelected(id: string) {
  return selected.value.has(id)
}

function toggleSelect(id: string) {
  const next = new Set(selected.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  selected.value = next
}

function selectAllVisible() {
  selected.value = allVisibleSelected.value ? new Set() : new Set(filtered.value.map((m) => m.id))
}

function selectGroup(items: MappingCard[], checked: boolean) {
  const next = new Set(selected.value)
  for (const m of items) {
    if (checked) next.add(m.id)
    else next.delete(m.id)
  }
  selected.value = next
}

function clearSelection() {
  selected.value = new Set()
}

async function copyText(text: string, key: string) {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
  } catch {
    const textarea = document.createElement("textarea")
    textarea.value = text
    document.body.appendChild(textarea)
    textarea.select()
    document.execCommand("copy")
    document.body.removeChild(textarea)
  }
  copied.value = key
  window.setTimeout(() => {
    if (copied.value === key) copied.value = ""
  }, 1500)
  notice.value = "命令已复制。"
}

function openMultiCommand() {
  if (!selected.value.size) return
  commandOpen.value = true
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

function onProtocolChange() {
  protocolTouched.value = true
  form.targetPort = defaultPorts[form.protocol] ?? 0
  if (form.protocol !== "tcp") form.tcpPort = 0
}

function openCreate() {
  editingID.value = null
  protocolTouched.value = false
  recommendation.value = ""
  Object.assign(form, {
    name: "",
    group: "",
    protocol: "http",
    targetHost: "localhost",
    targetPort: 80,
    subdomain: "",
    anonymous: false,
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
    tcpPort: m.protocol === "tcp" && (m.tcp_port ?? 0) > 0 && !allowedPorts.value.includes(m.tcp_port ?? 0)
      ? 0
      : m.tcp_port ?? 0,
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
    base.tcp_port = 0
  } else if (form.protocol === "tcp") {
    base.tcp_mode = tcpPortValue.value > 0 ? "fixed" : "auto"
    base.tcp_port = tcpPortValue.value > 0 ? tcpPortValue.value : 0
  } else {
    // SSH/VNC/RDP 的 Web 入口是默认形态；原生 TCP 通过 CLI/API 显式配置。
    base.tcp_mode = "none"
    base.tcp_port = 0
  }
  if (editingID.value) base.enabled = form.enabled
  return base
}

async function save() {
  error.value = ""
  if (tcpError.value) {
    error.value = tcpError.value
    return
  }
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

function openMapping(m: MappingCard) {
  if (m.url) window.open(m.url, "_blank", "noopener")
  else if (m.web_path) window.open(m.web_path, "_blank", "noopener")
}

onMounted(load)
</script>

<template>
  <div class="space-y-3">
    <div class="flex flex-wrap items-center justify-between gap-2">
      <div>
        <h1 class="text-lg font-semibold sm:text-xl">映射</h1>
        <p class="text-xs text-neutral-500">{{ onlineCount }} 在线 / 共 {{ mappings.length }} 个 · 配额 {{ state.me?.quotas.max_mappings ?? "-" }} · 勾选多项可生成一条命令</p>
      </div>
      <Button size="sm" @click="openCreate">新建映射</Button>
    </div>

    <Alert v-if="error" tone="error">{{ error }}</Alert>
    <Alert v-if="notice" tone="success">{{ notice }}</Alert>

    <div class="flex flex-wrap items-end gap-2">
      <div class="min-w-48 flex-1">
        <Input v-model="search" placeholder="搜索名称、子域、目标或 ID" />
      </div>
      <div>
        <Label class="sr-only">协议</Label>
        <select v-model="protocolFilter" class="h-9 rounded-md border border-neutral-300 bg-white px-2 text-sm dark:border-neutral-700 dark:bg-neutral-900">
          <option value="all">全部</option>
          <option v-for="p in protocols" :key="p.value" :value="p.value">{{ p.label }}</option>
        </select>
      </div>
      <div>
        <Label class="sr-only">状态</Label>
        <select v-model="statusFilter" class="h-9 rounded-md border border-neutral-300 bg-white px-2 text-sm dark:border-neutral-700 dark:bg-neutral-900">
          <option value="all">全部</option>
          <option value="online">在线</option>
          <option value="offline">离线</option>
          <option value="disabled">停用</option>
        </select>
      </div>
    </div>

    <div class="flex flex-wrap items-center gap-2 rounded-lg border border-neutral-200 px-3 py-2 text-sm dark:border-neutral-800">
      <label class="flex items-center gap-2">
        <input type="checkbox" class="h-4 w-4" :checked="allVisibleSelected" @change="selectAllVisible" />
        全选当前筛选
      </label>
      <span class="text-neutral-500">已选 {{ selected.size }} 项</span>
      <Button size="sm" :disabled="!selected.size" @click="openMultiCommand">生成一条命令</Button>
      <Button v-if="selected.size" size="sm" variant="ghost" @click="clearSelection">清空</Button>
    </div>

    <div v-if="loading" class="text-sm text-neutral-500">加载中…</div>
    <div v-else-if="!filtered.length" class="rounded-xl border border-dashed border-neutral-300 p-8 text-center text-sm text-neutral-500 dark:border-neutral-700">
      没有匹配的映射。点击“新建映射”开始。
    </div>

    <section v-for="group in groups" :key="group.name" class="space-y-2">
      <div class="flex items-center justify-between">
        <h2 class="text-sm font-medium text-neutral-500">{{ group.name }}（{{ group.items.length }}）</h2>
        <label class="flex items-center gap-1 text-xs text-neutral-500">
          <input
            type="checkbox"
            class="h-3.5 w-3.5"
            :checked="group.items.every((m) => isSelected(m.id))"
            @change="selectGroup(group.items, ($event.target as HTMLInputElement).checked)"
          />
          选择本组
        </label>
      </div>
      <Card class="divide-y divide-neutral-200 p-0 dark:divide-neutral-800">
        <article v-for="m in group.items" :key="m.id" class="flex gap-3 p-4">
          <input
            type="checkbox"
            class="mt-1 h-4 w-4 shrink-0"
            :checked="isSelected(m.id)"
            :aria-label="`选择 ${m.name}`"
            @change="toggleSelect(m.id)"
          />
          <div class="min-w-0 flex-1 space-y-2">
            <div class="flex flex-wrap items-start justify-between gap-2">
              <div class="min-w-0 space-y-1">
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
              </div>
              <div class="flex shrink-0 items-center gap-2">
                <span class="text-xs text-neutral-500">{{ m.enabled ? "启用" : "停用" }}</span>
                <button
                  type="button"
                  role="switch"
                  :aria-checked="m.enabled"
                  :aria-label="m.enabled ? `停用 ${m.name}` : `启用 ${m.name}`"
                  class="relative inline-flex h-5 w-9 items-center rounded-full transition-colors"
                  :class="m.enabled ? 'bg-blue-600' : 'bg-neutral-300 dark:bg-neutral-700'"
                  @click="toggle(m)"
                >
                  <span
                    class="inline-block h-4 w-4 transform rounded-full bg-white shadow transition-transform"
                    :class="m.enabled ? 'translate-x-4' : 'translate-x-0.5'"
                  />
                </button>
              </div>
            </div>

            <div class="flex min-w-0 items-center gap-1">
              <code class="min-w-0 truncate font-mono text-[11px] text-neutral-400">{{ m.command }}</code>
              <button
                type="button"
                class="shrink-0 rounded-md p-1 text-neutral-500 hover:bg-neutral-100 hover:text-neutral-700 dark:hover:bg-neutral-800 dark:hover:text-neutral-200"
                :title="copied === m.id ? '已复制' : '复制命令'"
                :aria-label="`复制 ${m.name} 的命令`"
                @click="copyText(m.command, m.id)"
              >
                <Check v-if="copied === m.id" class="h-3.5 w-3.5" />
                <Copy v-else class="h-3.5 w-3.5" />
              </button>
            </div>

            <div class="flex flex-wrap justify-end gap-2">
              <Button v-if="m.url || m.web_path" size="sm" variant="outline" @click="openMapping(m)">打开</Button>
              <Button size="sm" variant="outline" @click="openEdit(m)">编辑</Button>
              <Button size="sm" variant="destructive" @click="remove(m)">删除</Button>
            </div>
          </div>
        </article>
      </Card>
    </section>

    <div v-if="commandOpen" class="fixed inset-0 z-50 flex items-start justify-center overflow-y-auto bg-black/40 p-4">
      <div class="mt-12 w-full max-w-2xl rounded-xl border border-neutral-200 bg-white p-5 shadow-xl dark:border-neutral-800 dark:bg-neutral-900">
        <div class="flex items-center justify-between gap-3">
          <h2 class="text-lg font-semibold">合并命令（{{ selectedMappings.length }} 条映射）</h2>
          <Button variant="outline" size="sm" @click="commandOpen = false">关闭</Button>
        </div>
        <p class="mt-1 text-xs text-neutral-500">在末尾追加新的 <code>-R</code> 即可继续增加映射；命令使用当前账号与 SSH 端口。</p>
        <pre class="mt-3 max-h-64 overflow-auto whitespace-pre-wrap break-all rounded-md bg-neutral-100 p-3 font-mono text-xs dark:bg-neutral-950">{{ combinedCommand }}</pre>
        <div class="mt-4 flex justify-end gap-2">
          <Button @click="copyText(combinedCommand, 'combined')">
            <Check v-if="copied === 'combined'" class="mr-1 h-4 w-4" />
            <Copy v-else class="mr-1 h-4 w-4" />
            复制命令
          </Button>
        </div>
      </div>
    </div>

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
                @change="onProtocolChange"
              >
                <option v-for="p in protocols" :key="p.value" :value="p.value" :disabled="p.value === 'tcp' && !allowTCP">
                  {{ p.label }}{{ p.value === "tcp" && !allowTCP ? "（未授权）" : "" }}
                </option>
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
            <div v-else-if="form.protocol === 'tcp'" class="space-y-1.5 md:col-span-2">
              <Label>公网 TCP 端口（留空自动分配）</Label>
              <Input
                v-model.number="form.tcpPort"
                type="number"
                min="1"
                max="65535"
                :disabled="!allowTCP || !allowedPorts.length"
                :placeholder="allowedPorts.length ? '留空随机，或填写允许的固定端口' : '无固定端口权限，将自动分配'"
                :list="allowedPorts.length ? 'allowed-tcp-ports' : undefined"
              />
              <datalist v-if="allowedPorts.length" id="allowed-tcp-ports">
                <option v-for="port in allowedPorts" :key="port" :value="port" />
              </datalist>
              <p class="text-xs text-neutral-500">
                {{ allowedPorts.length ? `可指定端口：${allowedPorts.join("、")}` : "留空时使用端口池随机分配；没有固定端口权限时不能填写数字。" }}
              </p>
            </div>
          </div>
          <p v-if="recommendation" class="text-xs text-neutral-500">{{ recommendation }}</p>
          <p v-if="tcpError" class="text-xs text-red-600 dark:text-red-400">{{ tcpError }}</p>
          <label v-if="form.protocol === 'http'" class="flex items-center gap-2 text-sm">
            <input v-model="form.anonymous" type="checkbox" />
            允许匿名访问（默认仅所有者可访问）
          </label>
          <label v-if="editingID" class="flex items-center gap-2 text-sm">
            <input v-model="form.enabled" type="checkbox" />
            启用映射
          </label>
          <p class="text-xs text-neutral-500">协议或公网端口变化会关闭在线绑定，需要重新执行客户端命令；声明目标只用于展示。SSH/VNC/RDP 默认仅 Web 入口。</p>
          <div class="flex justify-end gap-2 pt-2">
            <Button variant="outline" @click="editorOpen = false">取消</Button>
            <Button type="submit" :disabled="saving || !!tcpError">{{ saving ? "保存中…" : "保存" }}</Button>
          </div>
        </form>
      </div>
    </div>
  </div>
</template>
