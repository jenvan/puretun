<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from "vue"
import { Check, Copy, ExternalLink, KeyRound, Pencil, Plus, RefreshCw, Trash2 } from "lucide-vue-next"
import { api, ApiError, type MappingCard, type MappingKey } from "@/lib/api"
import { state } from "@/lib/session"
import Button from "@/components/ui/Button.vue"
import Input from "@/components/ui/Input.vue"
import Label from "@/components/ui/Label.vue"
import Alert from "@/components/ui/Alert.vue"
import Switch from "@/components/ui/Switch.vue"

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
  tcpAccess: "ssh" as "direct" | "ssh",
  rewriteHost: false,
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
  if (form.tcpAccess === "ssh") return ""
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
    items: items.sort((a, b) => a.name.localeCompare(b.name, "zh-CN") || a.id.localeCompare(b.id)),
  }))
})

const selectedMappings = computed(() => mappings.value.filter((m) => selected.value.has(m.id)))
const onlineCount = computed(() => mappings.value.filter((m) => m.enabled && m.online).length)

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

function accessText(m: MappingCard): string {
  if (m.protocol === "http") return m.url ?? "-"
  if (m.protocol === "tcp") {
    if (m.tcp_access === "ssh") return "SSH 本地转发（不开放公网端口）"
    if (m.public_address) return m.public_address
    if (m.tcp_mode === "auto") return "随机端口（在线后可见）"
    if (m.tcp_mode === "fixed") return `端口 ${m.tcp_port ?? ""}（离线，预约保留）`
  }
  return "仅 Web 入口"
}

function protocolClass(protocol: MappingCard["protocol"]): string {
  switch (protocol) {
    case "http": return "bg-blue-100 text-blue-700 dark:bg-blue-950 dark:text-blue-300"
    case "tcp": return "bg-amber-100 text-amber-700 dark:bg-amber-950 dark:text-amber-300"
    case "ssh": return "bg-emerald-100 text-emerald-700 dark:bg-emerald-950 dark:text-emerald-300"
    case "vnc": return "bg-violet-100 text-violet-700 dark:bg-violet-950 dark:text-violet-300"
    case "rdp": return "bg-rose-100 text-rose-700 dark:bg-rose-950 dark:text-rose-300"
    default: return "bg-neutral-100 text-neutral-600 dark:bg-neutral-800 dark:text-neutral-300"
  }
}

function commandFor(list: MappingCard[]): string {
  if (!list.length) return ""
  const first = list[0]
  const forwards = list.map((m) => `-R ${m.id}:0:${m.target_host || "<目标主机>"}:${m.target_port || 0}`)
  return `ssh -T -p ${first.ssh_port} ${first.username}@${first.ssh_host} ${forwards.join(" ")}`
}

function openHref(m: MappingCard): string | undefined {
  if (m.protocol === "http" && m.url) return `/open/${m.id}`
  return m.url || m.web_path || undefined
}

const combinedCommand = computed(() => commandFor(selectedMappings.value))
const reconnectCommand = computed(() => {
  if (!combinedCommand.value) return ""
  // 保留字面量 \n（反斜杠+n），复制结果才是单行 shell，而不是真实换行。
  return `trap 'printf "\\nBye ~\\n"; exit 0' INT; while true; do printf "\\nStarting ...\\n"; ${combinedCommand.value}; printf "\\nPress Ctrl + C to exit in 3 seconds ...\\n"; sleep 3; done`
})

function isSelected(id: string) {
  return selected.value.has(id)
}

function toggleSelect(id: string) {
  const next = new Set(selected.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  selected.value = next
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

watch(
  () => form.targetPort,
  (port) => {
    const map: Record<number, { protocol: MappingCard["protocol"]; label: string }> = {
      22: { protocol: "ssh", label: "SSH" },
      5900: { protocol: "vnc", label: "VNC" },
      3389: { protocol: "rdp", label: "RDP" },
    }
    const hit = map[Number(port)]
    recommendation.value = hit ? `目标端口 ${port} 通常对应 ${hit.label}` : ""
    if (hit && !protocolTouched.value) form.protocol = hit.protocol
  },
)

function onProtocolChange() {
  protocolTouched.value = true
  form.targetPort = defaultPorts[form.protocol] ?? 0
  if (form.protocol === "tcp") form.tcpAccess = "ssh"
  else form.tcpPort = 0
  if (form.protocol !== "http") form.rewriteHost = false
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
    tcpAccess: "ssh",
    rewriteHost: false,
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
    tcpAccess: m.tcp_access ?? "direct",
    rewriteHost: m.rewrite_host ?? false,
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
    base.rewrite_host = form.rewriteHost
    base.tcp_mode = "none"
    base.tcp_port = 0
  } else if (form.protocol === "tcp") {
    base.tcp_access = form.tcpAccess
    base.tcp_mode = form.tcpAccess === "ssh" ? "auto" : tcpPortValue.value > 0 ? "fixed" : "auto"
    base.tcp_port = form.tcpAccess === "direct" && tcpPortValue.value > 0 ? tcpPortValue.value : 0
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

const accessMapping = ref<MappingCard | null>(null)
const mappingKeys = ref<MappingKey[]>([])
const keyName = ref("")
const keyPublicKey = ref("")
const keyBusy = ref(false)
const keyLoading = ref(false)
const keyError = ref("")
const keyNotice = ref("")
const localPort = ref(13306)
const accessCopied = ref("")

function ownerAccessCommand(m: MappingCard) {
  return `ssh -N -p ${m.ssh_port} ${m.username}@${m.ssh_host} -L ${localPort.value}:${m.id}:${m.target_port}`
}

function mappingKeyAccessCommand(m: MappingCard) {
  return `ssh -i ~/.ssh/puretun-${m.id} -N -p ${m.ssh_port} ${m.username}@${m.ssh_host} -L ${localPort.value}:${m.id}:${m.target_port}`
}

function keygenCommand(m: MappingCard) {
  return `ssh-keygen -t ed25519 -f ~/.ssh/puretun-${m.id} -C "puretun-${m.id}"`
}

function publicKeyFromFileCommand(m: MappingCard) {
  return `cat ~/.ssh/puretun-${m.id}.pub`
}

async function loadAccessKeys(id: string) {
  keyLoading.value = true
  keyError.value = ""
  try {
    const resp = await api.get<{ keys: MappingKey[] }>(`/api/mappings/${id}/keys`)
    mappingKeys.value = resp.keys ?? []
  } catch (err) {
    keyError.value = err instanceof ApiError ? err.message : "读取访问密钥失败"
  } finally {
    keyLoading.value = false
  }
}

async function openAccess(m: MappingCard) {
  accessMapping.value = m
  keyName.value = ""
  keyPublicKey.value = ""
  keyError.value = ""
  keyNotice.value = ""
  accessCopied.value = ""
  localPort.value = 13306
  mappingKeys.value = []
  await loadAccessKeys(m.id)
}

function closeAccess() {
  accessMapping.value = null
  mappingKeys.value = []
  keyError.value = ""
  keyNotice.value = ""
}

async function addAccessKey() {
  if (!accessMapping.value || !keyName.value.trim() || !keyPublicKey.value.trim()) return
  keyBusy.value = true
  keyError.value = ""
  keyNotice.value = ""
  try {
    await api.post(`/api/mappings/${accessMapping.value.id}/keys`, {
      name: keyName.value.trim(),
      public_key: keyPublicKey.value.trim(),
    })
    keyName.value = ""
    keyPublicKey.value = ""
    keyNotice.value = "访问公钥已添加；对方现在可以使用该私钥建立 SSH 本地转发。"
    await loadAccessKeys(accessMapping.value.id)
  } catch (err) {
    keyError.value = err instanceof ApiError ? err.message : "添加访问公钥失败"
  } finally {
    keyBusy.value = false
  }
}

async function removeAccessKey(key: MappingKey) {
  if (!accessMapping.value) return
  if (!window.confirm(`撤销访问公钥「${key.name}」？对方将不能再访问该映射。`)) return
  keyBusy.value = true
  keyError.value = ""
  keyNotice.value = ""
  try {
    await api.del(`/api/mappings/${accessMapping.value.id}/keys/${key.id}`)
    keyNotice.value = "访问公钥已撤销。"
    await loadAccessKeys(accessMapping.value.id)
  } catch (err) {
    keyError.value = err instanceof ApiError ? err.message : "撤销访问公钥失败"
  } finally {
    keyBusy.value = false
  }
}

async function copyAccess(text: string, key: string) {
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
  accessCopied.value = key
  window.setTimeout(() => {
    if (accessCopied.value === key) accessCopied.value = ""
  }, 1500)
}

onMounted(load)
</script>

<template>
  <div class="space-y-3">
    <div class="h-[3.25rem] sm:hidden" />
    <div data-mobile-bar="mappings" class="fixed inset-x-0 top-14 z-20 border-b border-neutral-200/80 bg-neutral-50/95 px-4 py-2 backdrop-blur dark:border-neutral-800/80 dark:bg-neutral-950/95 sm:static sm:mx-0 sm:border-0 sm:bg-transparent sm:p-0 sm:backdrop-blur-none">
      <div class="mx-auto flex max-w-6xl flex-wrap items-center gap-2">
        <div class="min-w-40 flex-1"><Input v-model="search" placeholder="搜索映射" /></div>
        <select v-model="protocolFilter" class="h-9 rounded-md border border-neutral-300 bg-white px-2 text-xs dark:border-neutral-700 dark:bg-neutral-900">
          <option value="all">全部协议</option>
          <option v-for="p in protocols" :key="p.value" :value="p.value">{{ p.label }}</option>
        </select>
        <select v-model="statusFilter" class="h-9 rounded-md border border-neutral-300 bg-white px-2 text-xs dark:border-neutral-700 dark:bg-neutral-900">
          <option value="all">全部状态</option>
          <option value="online">在线</option>
          <option value="offline">离线</option>
          <option value="disabled">停用</option>
        </select>
        <div class="hidden sm:block"><Button size="sm" @click="openCreate">新建映射</Button></div>
      </div>
    </div>

    <Alert v-if="error" tone="error">{{ error }}</Alert>
    <Alert v-if="notice" tone="success">{{ notice }}</Alert>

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
      <section class="divide-y divide-neutral-200 rounded-xl border border-neutral-200 bg-white shadow-sm dark:divide-neutral-800 dark:border-neutral-800 dark:bg-neutral-900">
        <article v-for="m in group.items" :key="m.id" class="p-2.5 sm:p-4">
          <div class="flex items-center justify-between gap-3">
            <div class="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
              <span class="text-[15px] font-medium">{{ m.name }}</span>
              <span class="rounded px-1.5 py-0.5 text-[10px] font-medium uppercase tracking-wide" :class="protocolClass(m.protocol)">{{ m.protocol }}</span>
              <span class="inline-flex items-center gap-1 text-[11px]" :class="m.online ? 'text-emerald-600 dark:text-emerald-400' : 'text-neutral-400 dark:text-neutral-500'">
                <span class="h-1.5 w-1.5 rounded-full" :class="m.online ? 'bg-emerald-500' : 'bg-neutral-300 dark:bg-neutral-600'" />
                {{ m.online ? "在线" : "离线" }}<span v-if="m.protocol === 'http' && m.anonymous" class="font-normal opacity-60">（匿名）</span>
              </span>
              <span v-if="m.protocol === 'http' && m.rewrite_host" class="rounded bg-violet-50 px-1.5 py-0.5 text-[10px] font-medium text-violet-700 dark:bg-violet-950/60 dark:text-violet-300">Host/Origin 改写</span>
            </div>
            <div class="flex shrink-0 items-center gap-2">
              <span class="whitespace-nowrap text-[11px] text-neutral-500">{{ m.enabled ? "启用" : "停用" }}</span>
              <button
                type="button"
                role="switch"
                :aria-checked="m.enabled"
                :aria-label="m.enabled ? `停用 ${m.name}` : `启用 ${m.name}`"
                class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors"
                :class="m.enabled ? 'bg-blue-600' : 'bg-neutral-300 dark:bg-neutral-700'"
                @click="toggle(m)"
              >
                <span class="inline-block h-4 w-4 transform rounded-full bg-white shadow transition-transform" :class="m.enabled ? 'translate-x-4' : 'translate-x-0.5'" />
              </button>
              <input
                type="checkbox"
                class="h-4 w-4"
                :checked="isSelected(m.id)"
                :aria-label="`选择 ${m.name}`"
                @change="toggleSelect(m.id)"
              />
            </div>
          </div>

          <div class="mt-2 space-y-1.5">
            <p class="text-xs leading-6 text-neutral-500">
              目标 {{ m.target_host || "未声明" }}:{{ m.target_port || "-" }} · ↓{{ formatBytes(m.bytes_in) }} ↑{{ formatBytes(m.bytes_out) }}
            </p>
            <div class="flex items-center justify-between gap-2">
              <p class="min-w-0 truncate font-mono text-xs leading-6 text-neutral-600 dark:text-neutral-300">{{ accessText(m) }}</p>
              <a
                v-if="m.protocol !== 'tcp' && m.online && openHref(m)"
                :href="openHref(m)"
                target="_blank"
                rel="noopener"
                class="inline-flex shrink-0 items-center gap-1 rounded-md px-1.5 py-1 text-[11px] font-medium text-blue-600 hover:bg-blue-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-blue-500/40 dark:text-blue-400 dark:hover:bg-blue-950/40"
                title="在线，在新标签页打开"
              >
                <ExternalLink class="h-3.5 w-3.5" />打开
              </a>
              <button
                v-else-if="m.protocol === 'tcp'"
                type="button"
                class="inline-flex shrink-0 items-center gap-1 rounded-md px-1.5 py-1 text-[11px] font-medium text-blue-600 hover:bg-blue-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-blue-500/40 dark:text-blue-400 dark:hover:bg-blue-950/40"
                title="访问与密钥"
                :aria-label="`管理 ${m.name} 的访问密钥`"
                @click="openAccess(m)"
              >
                <KeyRound class="h-3.5 w-3.5" />访问
              </button>
            </div>
          </div>

          <div class="mt-3 flex flex-wrap items-center justify-end gap-2">
            <div class="-mr-2 flex items-center gap-1">
              <button
                type="button"
                class="flex items-center gap-1 rounded px-2 py-1 text-[11px] text-neutral-500 hover:bg-neutral-100 hover:text-neutral-900 dark:hover:bg-neutral-800 dark:hover:text-neutral-100"
                :title="copied === m.id ? '已复制' : '复制命令'"
                :aria-label="`复制 ${m.name} 的命令`"
                @click="copyText(m.command, m.id)"
              >
                <Check v-if="copied === m.id" class="h-3.5 w-3.5" />
                <Copy v-else class="h-3.5 w-3.5" />
                <span class="hidden sm:inline">{{ copied === m.id ? "已复制" : "复制" }}</span>
              </button>
              <button type="button" class="flex items-center gap-1 rounded px-2 py-1 text-[11px] text-neutral-500 hover:bg-neutral-100 hover:text-neutral-900 dark:hover:bg-neutral-800 dark:hover:text-neutral-100" @click="openEdit(m)">
                <Pencil class="h-3.5 w-3.5" /><span class="hidden sm:inline">编辑</span>
              </button>
              <button type="button" class="flex items-center gap-1 rounded px-2 py-1 text-[11px] text-neutral-500 hover:bg-red-50 hover:text-red-600 dark:hover:bg-red-950/40 dark:hover:text-red-400" @click="remove(m)">
                <Trash2 class="h-3.5 w-3.5" /><span class="hidden sm:inline">删除</span>
              </button>
            </div>
          </div>
        </article>
      </section>
    </section>

    <div v-if="selected.size" class="fixed inset-x-0 bottom-16 z-40 mx-auto max-w-3xl px-3 sm:bottom-5">
      <div class="flex items-center gap-2 rounded-xl border border-neutral-200 bg-white/95 p-2 shadow-xl backdrop-blur dark:border-neutral-700 dark:bg-neutral-900/95">
        <span class="shrink-0 text-xs text-neutral-500">{{ selected.size }} 项</span>
        <code class="min-w-0 flex-1 truncate rounded bg-neutral-100 px-2 py-1 font-mono text-[11px] text-neutral-700 dark:bg-neutral-950 dark:text-neutral-300">{{ combinedCommand }}</code>
        <button type="button" class="shrink-0 rounded p-1.5 text-neutral-500 hover:bg-neutral-100 hover:text-neutral-900 dark:hover:bg-neutral-800 dark:hover:text-neutral-100" title="复制命令" @click="copyText(combinedCommand, 'combined')">
          <Check v-if="copied === 'combined'" class="h-4 w-4" /><Copy v-else class="h-4 w-4" />
        </button>
        <button
          type="button"
          class="shrink-0 rounded p-1.5 text-neutral-500 hover:bg-neutral-100 hover:text-neutral-900 dark:hover:bg-neutral-800 dark:hover:text-neutral-100"
          :title="copied === 'reconnect' ? '已复制自动重连命令' : '复制自动重连命令（Ctrl+C 退出）'"
          aria-label="复制自动重连命令"
          @click="copyText(reconnectCommand, 'reconnect')"
        >
          <Check v-if="copied === 'reconnect'" class="h-4 w-4" /><RefreshCw v-else class="h-4 w-4" />
        </button>
        <button type="button" class="shrink-0 text-xs text-neutral-500 hover:text-neutral-900 dark:hover:text-neutral-100" @click="clearSelection">清空</button>
      </div>
    </div>

    <button
      v-if="!selected.size"
      type="button"
      class="fixed bottom-20 right-4 z-40 flex h-12 w-12 items-center justify-center rounded-full bg-blue-600 text-white shadow-lg shadow-blue-600/30 sm:hidden"
      aria-label="新建映射"
      @click="openCreate"
    >
      <Plus class="h-5 w-5" />
    </button>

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
            <div v-if="form.protocol === 'http'" class="space-y-1.5">
              <Label>子域（留空自动生成）</Label>
              <Input v-model="form.subdomain" placeholder="alice" />
            </div>
            <div v-else-if="form.protocol === 'tcp' && form.tcpAccess === 'direct'" class="space-y-1.5">
              <Label>公网 TCP 端口（留空自动分配）</Label>
              <Input
                v-model.number="form.tcpPort"
                type="number"
                min="1"
                max="65535"
                :disabled="!allowTCP || !allowedPorts.length"
                :placeholder="allowedPorts.length ? '留空随机或填写固定端口' : '无固定端口权限，将自动分配'"
                :list="allowedPorts.length ? 'allowed-tcp-ports' : undefined"
              />
              <datalist v-if="allowedPorts.length" id="allowed-tcp-ports">
                <option v-for="port in allowedPorts" :key="port" :value="port" />
              </datalist>
            </div>
            <div v-else class="hidden md:block" aria-hidden="true" />
            <div class="space-y-1.5">
              <Label>目标主机</Label>
              <Input v-model="form.targetHost" placeholder="localhost" />
            </div>
            <div class="space-y-1.5">
              <Label>目标端口</Label>
              <Input v-model.number="form.targetPort" type="number" min="0" max="65535" />
            </div>
          </div>
          <div v-if="form.protocol === 'tcp'" class="rounded-xl border border-neutral-200 p-3 dark:border-neutral-800">
            <div class="flex items-center justify-between gap-3">
              <div>
                <p class="text-sm font-medium">公网 TCP 直连</p>
                <p class="mt-0.5 text-xs text-neutral-500">关闭后仅支持 SSH 本地转发。</p>
              </div>
              <Switch
                :model-value="form.tcpAccess === 'direct'"
                label="允许公网 TCP 直连"
                @update:model-value="form.tcpAccess = $event ? 'direct' : 'ssh'"
              />
            </div>
            <p v-if="form.tcpAccess === 'direct'" class="mt-2 text-xs text-amber-600 dark:text-amber-400">
              公网直连无访问控制。
            </p>
          </div>
          <p v-if="recommendation" class="text-xs text-neutral-500">{{ recommendation }}</p>
          <p v-if="tcpError" class="text-xs text-red-600 dark:text-red-400">{{ tcpError }}</p>
          <div v-if="form.protocol === 'http'" class="rounded-xl border border-neutral-200 p-3 dark:border-neutral-800">
            <div class="flex items-center justify-between gap-3">
              <p class="text-sm font-medium">允许匿名访问</p>
              <Switch v-model="form.anonymous" label="允许匿名访问" />
            </div>
            <p class="mt-1 text-xs text-neutral-500">关闭后仅所有者可访问。</p>
          </div>
          <div v-if="form.protocol === 'http'" class="rounded-xl border border-neutral-200 p-3 dark:border-neutral-800">
            <div class="flex items-center justify-between gap-3">
              <div>
                <p class="text-sm font-medium">Host 与 Origin 使用目标地址</p>
                <p class="mt-0.5 text-xs text-neutral-500">开启后上游收到 Host 和 Origin 为目标主机:端口；默认保留原始值。</p>
              </div>
              <Switch v-model="form.rewriteHost" label="Host 与 Origin 使用目标地址" />
            </div>
          </div>
          <p v-if="form.protocol === 'tcp' && form.tcpAccess === 'direct' && allowedPorts.length" class="text-xs text-neutral-500">
            可用固定端口：{{ allowedPorts.join("、") }}
          </p>
          <p v-if="editingID" class="text-xs text-neutral-500">协议、端口或访问方式变化后需重新执行命令。</p>
          <div class="flex items-center justify-between gap-3 pt-2">
            <div v-if="editingID" class="flex items-center gap-2 text-sm text-neutral-600 dark:text-neutral-300">
              <Switch v-model="form.enabled" label="启用映射" />
              <span>启用映射</span>
            </div>
            <div class="ml-auto flex justify-end gap-2">
              <Button variant="outline" @click="editorOpen = false">取消</Button>
              <Button type="submit" :disabled="saving || !!tcpError">{{ saving ? "保存中…" : "保存" }}</Button>
            </div>
          </div>
        </form>
      </div>
    </div>

    <div v-if="accessMapping" class="fixed inset-0 z-50 flex items-start justify-center overflow-y-auto bg-black/40 p-4">
      <div class="mt-8 w-full max-w-2xl rounded-2xl border border-neutral-200 bg-white p-5 shadow-xl sm:p-6 dark:border-neutral-800 dark:bg-neutral-900">
        <div class="flex items-start justify-between gap-3">
          <div>
            <h2 class="text-lg font-semibold">访问与密钥</h2>
            <p class="mt-1 text-xs text-neutral-500">{{ accessMapping.name }} · TCP · {{ accessMapping.tcp_access === "ssh" ? "仅 SSH 本地转发" : "公网直连 + SSH 本地转发" }}</p>
          </div>
          <Button variant="ghost" size="sm" @click="closeAccess">关闭</Button>
        </div>

        <Alert v-if="keyError" tone="error" class="mt-3">{{ keyError }}</Alert>
        <Alert v-if="keyNotice" tone="success" class="mt-3">{{ keyNotice }}</Alert>

        <div v-if="accessMapping.tcp_access === 'direct'" class="mt-4 rounded-lg border border-amber-200 bg-amber-50 p-3 text-xs leading-5 text-amber-800 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-200">
          该映射当前开放了公网 TCP 直连端口，访问密钥不会保护这个公网端口；如不需要直连，请在编辑映射中关闭“公网 TCP 直连”。
        </div>

        <div class="mt-4 rounded-xl border border-neutral-200 p-4 dark:border-neutral-800">
          <div class="flex items-center justify-between gap-3">
            <h3 class="text-sm font-semibold">自己的 SSH 访问 ({{ accessMapping.username }})</h3>
            <div class="flex items-center gap-1.5 text-xs text-neutral-500">
              本地端口
              <input v-model.number="localPort" type="number" min="1" max="65535" class="h-8 w-20 rounded-md border border-neutral-300 bg-white px-2 text-xs dark:border-neutral-700 dark:bg-neutral-900" />
            </div>
          </div>
          <p class="mt-1 text-xs text-neutral-500">使用你的账号公钥或密码，通过 SSH 本地转发访问；不需要额外添加访问密钥。</p>
          <div class="mt-3 flex items-start gap-2">
            <code class="min-w-0 flex-1 break-all rounded-lg bg-neutral-100 p-2 font-mono text-[11px] leading-5 dark:bg-neutral-950">{{ ownerAccessCommand(accessMapping) }}</code>
            <Button size="sm" variant="outline" @click="copyAccess(ownerAccessCommand(accessMapping), 'owner')">{{ accessCopied === "owner" ? "已复制" : "复制" }}</Button>
          </div>
        </div>

        <div class="mt-4 rounded-xl border border-neutral-200 p-4 dark:border-neutral-800">
          <h3 class="text-sm font-semibold">映射级访问密钥</h3>
          <p class="mt-1 text-xs leading-5 text-neutral-500">
            对方只需生成一把 SSH 密钥并把公钥添加到这里（无需 PureTun 账号）；对方使用私钥执行下面的命令，只能访问本映射。
          </p>
          <div class="mt-3 space-y-2">
            <div>
              <p class="mb-1 text-xs font-medium text-neutral-500">对方生成密钥</p>
              <div class="flex items-start gap-2">
                <code class="min-w-0 flex-1 break-all rounded-lg bg-neutral-100 p-2 font-mono text-[11px] dark:bg-neutral-950">{{ keygenCommand(accessMapping) }}</code>
                <Button size="sm" variant="outline" @click="copyAccess(keygenCommand(accessMapping), 'keygen')">{{ accessCopied === "keygen" ? "已复制" : "复制" }}</Button>
              </div>
            </div>
            <div>
              <p class="mb-1 text-xs font-medium text-neutral-500">对方访问命令</p>
              <div class="flex items-start gap-2">
                <code class="min-w-0 flex-1 break-all rounded-lg bg-neutral-100 p-2 font-mono text-[11px] leading-5 dark:bg-neutral-950">{{ mappingKeyAccessCommand(accessMapping) }}</code>
                <Button size="sm" variant="outline" @click="copyAccess(mappingKeyAccessCommand(accessMapping), 'key')">{{ accessCopied === "key" ? "已复制" : "复制" }}</Button>
              </div>
            </div>
            <p class="text-xs text-neutral-500">对方需把 <code class="font-mono">~/.ssh/puretun-{{ accessMapping.id }}.pub</code> 内容发给映射所有者，由所有者添加到下方。</p>
          </div>
        </div>

        <div class="mt-4 rounded-xl border border-neutral-200 p-4 dark:border-neutral-800">
          <div class="flex items-center justify-between gap-3">
            <h3 class="text-sm font-semibold">已添加的访问公钥</h3>
            <span class="text-xs text-neutral-500">{{ mappingKeys.length }} / 32</span>
          </div>
          <div v-if="keyLoading" class="mt-3 text-xs text-neutral-500">加载中…</div>
          <ul v-else-if="mappingKeys.length" class="mt-3 divide-y divide-neutral-100 dark:divide-neutral-800">
            <li v-for="key in mappingKeys" :key="key.id" class="flex items-center justify-between gap-3 py-2 text-sm">
              <div class="min-w-0">
                <p class="truncate font-medium">{{ key.name }}</p>
                <p class="mt-0.5 truncate font-mono text-[11px] text-neutral-500">{{ key.fingerprint }}</p>
              </div>
              <Button size="sm" variant="outline" class="shrink-0" :disabled="keyBusy" @click="removeAccessKey(key)">撤销</Button>
            </li>
          </ul>
          <p v-else class="mt-3 text-xs text-neutral-500">尚未添加访问公钥；映射所有者仍可使用自己的账号访问。</p>

          <form class="mt-4 grid gap-3 border-t border-neutral-200 pt-4 md:grid-cols-[1fr_2fr_auto] dark:border-neutral-800" @submit.prevent="addAccessKey">
            <div class="space-y-1.5">
              <Label>名称</Label>
              <Input v-model="keyName" required placeholder="例如 张三笔记本" />
            </div>
            <div class="space-y-1.5 md:row-span-2">
              <Label>公钥</Label>
              <textarea
                v-model="keyPublicKey"
                required
                rows="3"
                class="w-full resize-y rounded-md border border-neutral-300 bg-white px-2 py-1.5 font-mono text-xs dark:border-neutral-700 dark:bg-neutral-900"
                placeholder="ssh-ed25519 AAAA..."
              />
            </div>
            <div class="flex items-end">
              <Button type="submit" :disabled="keyBusy || !keyName.trim() || !keyPublicKey.trim()">{{ keyBusy ? "添加中…" : "添加公钥" }}</Button>
            </div>
          </form>
        </div>
      </div>
    </div>
  </div>
</template>
