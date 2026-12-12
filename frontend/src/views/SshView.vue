<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from "vue"
import { useRoute } from "vue-router"
import { api, ApiError, type MappingCard } from "@/lib/api"
import { loadGhostty } from "@/lib/assets"
import Button from "@/components/ui/Button.vue"
import Input from "@/components/ui/Input.vue"
import Label from "@/components/ui/Label.vue"
import Card from "@/components/ui/Card.vue"
import Alert from "@/components/ui/Alert.vue"
import Badge from "@/components/ui/Badge.vue"

const route = useRoute()
const mapping = ref<MappingCard | null>(null)
const loading = ref(true)
const error = ref("")
const username = ref("")
const password = ref("")
const privateKey = ref("")
const pendingFingerprint = ref("")
const pendingKeyType = ref("")
const status = ref<"idle" | "connecting" | "ready" | "closed">("idle")
const terminalEl = ref<HTMLElement | null>(null)
interface Term {
  cols: number
  rows: number
  write: (d: Uint8Array | string) => void
  dispose?: () => void
  onData: (cb: (d: string) => void) => void
  onResize: (cb: (s: { cols: number; rows: number }) => void) => void
  loadAddon?: (a: unknown) => void
  open?: (el: HTMLElement) => void
  focus?: () => void
}
interface Fit {
  fit: () => void
  dispose?: () => void
}
let ws: WebSocket | null = null
let term: Term | null = null
let fitAddon: Fit | null = null
const encoder = new TextEncoder()

const title = computed(() => mapping.value ? `${mapping.value.name} · SSH` : "SSH")

async function loadMapping() {
  loading.value = true
  try {
    const resp = await api.get<{ mappings: MappingCard[] }>("/api/mappings")
    mapping.value = (resp.mappings ?? []).find((m) => m.id === route.params.id) ?? null
    if (!mapping.value) error.value = "映射不存在或无权限"
    else if (mapping.value.protocol !== "ssh") error.value = "该映射不是 SSH 类型"
    else if (!mapping.value.online) error.value = "映射离线，请先在客户端建立隧道"
    else username.value = mapping.value.target_host === "localhost" ? "" : ""
  } catch (err) {
    error.value = err instanceof ApiError ? err.message : "读取映射失败"
  } finally {
    loading.value = false
  }
}

function wsURL(): string {
  const scheme = location.protocol === "https:" ? "wss" : "ws"
  return `${scheme}://${location.host}/api/ws/remote/${route.params.id}`
}

function sendJSON(v: unknown) {
  if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify(v))
}

function connect(trust = "", replaceHostkey = false) {
  error.value = ""
  status.value = "connecting"
  ws = new WebSocket(wsURL())
  ws.binaryType = "arraybuffer"
  ws.onopen = () => {
    sendJSON({
      type: "start",
      username: username.value.trim(),
      password: password.value,
      private_key: privateKey.value,
      trust,
      replace_hostkey: replaceHostkey,
      cols: term?.cols ?? 80,
      rows: term?.rows ?? 24,
    })
  }
  ws.onmessage = async (event) => {
    if (typeof event.data === "string") {
      let msg: Record<string, unknown>
      try {
        msg = JSON.parse(event.data)
      } catch {
        return
      }
      if (msg.type === "hostkey") {
        if (msg.changed) {
          pendingFingerprint.value = String(msg.fingerprint ?? "")
          pendingKeyType.value = String(msg.key_type ?? "")
          error.value = "目标主机密钥已变化，已阻断连接。核实目标后可按新指纹重新确认。"
          status.value = "idle"
          ws?.close()
          return
        }
        pendingFingerprint.value = String(msg.fingerprint ?? "")
        pendingKeyType.value = String(msg.key_type ?? "")
        status.value = "idle"
        ws?.close()
        return
      }
      if (msg.type === "ready") {
        status.value = "ready"
        await nextTick()
        fitAddon?.fit()
        term?.focus?.()
        return
      }
      if (msg.type === "error") {
        error.value = String(msg.message ?? "远程会话失败")
        status.value = "closed"
        return
      }
      if (msg.type === "exit") {
        status.value = "closed"
        return
      }
      return
    }
    if (event.data instanceof ArrayBuffer && term) term.write(new Uint8Array(event.data))
  }
  ws.onclose = () => {
    if (status.value === "ready") status.value = "closed"
  }
}

async function confirmFingerprint(replaceHostkey = false) {
  const fingerprint = pendingFingerprint.value
  if (!fingerprint) return
  pendingFingerprint.value = ""
  connect(fingerprint, replaceHostkey)
}

async function mountTerminal() {
  const mod = await loadGhostty()
  await mod.init()
  const TerminalCtor = mod.Terminal as unknown as new (opts?: Record<string, unknown>) => Term
  const FitCtor = mod.FitAddon as unknown as new () => Fit
  term = new TerminalCtor({
    fontSize: 14,
    fontFamily: '"SFMono-Regular", Menlo, Consolas, monospace',
    cursorBlink: true,
    theme: { background: "#111318", foreground: "#e5e7eb" },
  })
  fitAddon = new FitCtor()
  if (term?.loadAddon) term.loadAddon(fitAddon)
  await nextTick()
  term?.open?.(terminalEl.value as HTMLElement)
  term?.onData((data) => {
    if (ws?.readyState === WebSocket.OPEN) ws.send(encoder.encode(data))
  })
  term?.onResize(({ cols, rows }) => sendJSON({ type: "resize", cols, rows }))
  fitAddon?.fit()
}

function disconnect() {
  if (ws?.readyState === WebSocket.OPEN) sendJSON({ type: "close" })
  ws?.close()
  status.value = "closed"
}

onMounted(async () => {
  await loadMapping()
  if (!error.value) await mountTerminal()
})

onBeforeUnmount(() => {
  ws?.close()
  fitAddon?.dispose?.()
  term?.dispose?.()
})
</script>

<template>
  <div class="space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold">{{ title }}</h1>
        <p class="text-sm text-neutral-500" v-if="mapping">
          目标 {{ mapping.target_host || "由客户端决定" }}:{{ mapping.target_port || "-" }}
          <Badge :tone="mapping.online ? 'success' : 'warning'" class="ml-1">{{ mapping.online ? "在线" : "离线" }}</Badge>
        </p>
      </div>
      <div class="flex gap-2">
        <Button v-if="status === 'ready'" variant="outline" size="sm" @click="disconnect">断开</Button>
        <RouterLink to="/mappings"><Button variant="outline" size="sm">返回映射</Button></RouterLink>
      </div>
    </div>

    <Alert v-if="error" tone="error">{{ error }}</Alert>
    <Alert v-if="pendingFingerprint" tone="info">
      <p class="font-medium">首次连接需要确认目标主机指纹</p>
      <p class="mt-1 break-all font-mono text-xs">{{ pendingKeyType }} {{ pendingFingerprint }}</p>
      <p class="mt-1 text-xs">请与目标主机管理员核对；确认后会按用户与映射保存，密钥变化将阻断连接。</p>
      <div class="mt-2 flex flex-wrap gap-2">
        <Button size="sm" @click="confirmFingerprint(false)">确认并连接</Button>
        <Button v-if="error.includes('已变化')" size="sm" variant="destructive" @click="confirmFingerprint(true)">更新指纹并连接</Button>
        <Button size="sm" variant="outline" @click="pendingFingerprint = ''">取消</Button>
      </div>
    </Alert>

    <Card v-if="status !== 'ready' && !pendingFingerprint">
      <h2 class="text-base font-semibold">目标凭据</h2>
      <p class="mt-1 text-xs text-neutral-500">凭据仅用于本次连接，不写入数据库、日志或浏览器持久存储。</p>
      <form class="mt-3 grid gap-3 md:grid-cols-2" @submit.prevent="connect('')">
        <div class="space-y-1.5"><Label>目标用户名</Label><Input v-model="username" required autocomplete="off" /></div>
        <div class="space-y-1.5"><Label>目标密码</Label><Input v-model="password" type="password" autocomplete="off" /></div>
        <div class="space-y-1.5 md:col-span-2">
          <Label>或临时私钥（PEM/OpenSSH，不保存）</Label>
          <textarea v-model="privateKey" rows="3" class="w-full rounded-md border border-neutral-300 bg-white p-2 font-mono text-xs dark:border-neutral-700 dark:bg-neutral-900" placeholder="-----BEGIN OPENSSH PRIVATE KEY-----" />
        </div>
        <div class="md:col-span-2">
          <Button type="submit" :disabled="status === 'connecting' || !mapping?.online">{{ status === "connecting" ? "连接中…" : "连接目标" }}</Button>
        </div>
      </form>
    </Card>

    <Card :class="status === 'ready' ? '' : 'hidden'">
      <div ref="terminalEl" class="h-[60vh] min-h-80 w-full overflow-hidden rounded-md bg-[#111318]" />
      <p class="mt-2 text-xs text-neutral-500">Ctrl/Cmd+C 复制选区；窗口尺寸变化会自动发送 resize。</p>
    </Card>
  </div>
</template>
