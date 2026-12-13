<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue"
import { useRoute, useRouter } from "vue-router"
import { api, ApiError, type MappingCard } from "@/lib/api"
import { loadGhostty } from "@/lib/assets"

const route = useRoute()
const router = useRouter()
const mapping = ref<MappingCard | null>(null)

watch(
  mapping,
  (m) => {
    document.title = m?.name ? `${m.name} · SSH - PureTun` : "SSH - PureTun"
  },
  { immediate: true },
)
const terminalEl = ref<HTMLElement | null>(null)
const status = ref<"login" | "connecting" | "hostkey" | "ready" | "closed">("login")
const confirmLabel = ref("重连")
const keyPanelOpen = ref(false)
const privateKey = ref("")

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

let term: Term | null = null
let fitAddon: Fit | null = null
let ws: WebSocket | null = null
let username = ""
let password = ""
let line = ""
let phase: "username" | "password" | "connecting" | "hostkey" | "ready" | "closed" = "username"
let resizeHandler: (() => void) | null = null
let pendingTrust = ""
let pendingReplace = false
let usePrivateKey = false
const encoder = new TextEncoder()

function write(text: string) {
  term?.write(text)
}

function promptLogin() {
  username = ""
  password = ""
  line = ""
  pendingTrust = ""
  pendingReplace = false
  phase = "username"
  status.value = "login"
  confirmLabel.value = "重连"
  ws?.close()
  ws = null
  write("\r\nlogin as: ")
}

async function loadMapping() {
  try {
    const resp = await api.get<{ mappings: MappingCard[] }>("/api/mappings")
    mapping.value = (resp.mappings ?? []).find((m) => m.id === route.params.id) ?? null
    if (!mapping.value) write("\r\n[错误] 映射不存在或无权限\r\n")
    else if (mapping.value.protocol !== "ssh") write("\r\n[错误] 该映射不是 SSH 类型\r\n")
    else if (!mapping.value.online) write("\r\n[错误] 映射离线，请先在客户端建立隧道\r\n")
  } catch (err) {
    write(`\r\n[错误] ${err instanceof ApiError ? err.message : "读取映射失败"}\r\n`)
  }
}

function wsURL(): string {
  const scheme = location.protocol === "https:" ? "wss" : "ws"
  return `${scheme}://${location.host}/api/ws/remote/${route.params.id}`
}

function sendJSON(v: unknown) {
  if (ws?.readyState === WebSocket.OPEN) ws.send(JSON.stringify(v))
}

function connect(trust = "", replace = false) {
  status.value = "connecting"
  phase = "connecting"
  pendingTrust = trust
  pendingReplace = replace
  write(`\r\n正在连接 ${mapping.value?.target_host || "目标"}...\r\n`)
  ws = new WebSocket(wsURL())
  ws.binaryType = "arraybuffer"
  ws.onopen = () => {
    sendJSON({
      type: "start",
      username,
      password,
      trust,
      private_key: usePrivateKey ? privateKey.value : "",
      replace_hostkey: replace,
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
        pendingTrust = String(msg.fingerprint ?? "")
        pendingReplace = msg.changed === true
        phase = "hostkey"
        status.value = "hostkey"
        line = ""
        if (msg.changed) {
          write("\r\n@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@\r\n")
          write("@    WARNING: REMOTE HOST IDENTIFICATION HAS CHANGED!     @\r\n")
          write("@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@@\r\n")
          write(`目标主机密钥已变化。\r\n新指纹 ${pendingTrust}\r\n`)
          write("如已核实目标，输入 yes 更新指纹并继续，否则输入 no 取消：")
        } else {
          write(`\r\nThe authenticity of host '${mapping.value?.target_host || "target"}' can't be established.\r\n`)
          write(`${String(msg.key_type ?? "key")} key fingerprint is ${pendingTrust}.\r\n`)
          write("Are you sure you want to continue connecting (yes/no)? ")
        }
        ws?.close()
        return
      }
      if (msg.type === "ready") {
        phase = "ready"
        status.value = "ready"
        confirmLabel.value = "断开"
        password = ""
        privateKey.value = ""
        usePrivateKey = false
        write("\r\n")
        await nextTick()
        fitAddon?.fit()
        term?.focus?.()
        sendJSON({ type: "resize", cols: term?.cols ?? 80, rows: term?.rows ?? 24 })
        return
      }
      if (msg.type === "error") {
        phase = "closed"
        status.value = "closed"
        write(`\r\n\x1b[31m[错误] ${String(msg.message ?? "远程会话失败")}\x1b[0m\r\n`)
        return
      }
      if (msg.type === "exit") {
        phase = "closed"
        status.value = "closed"
        write(`\r\n[会话结束，退出码 ${String(msg.status ?? 0)}]\r\n`)
        return
      }
      return
    }
    if (event.data instanceof ArrayBuffer && term && phase === "ready") {
      term.write(new Uint8Array(event.data))
    }
  }
  ws.onerror = () => {
    if (phase === "connecting") {
      phase = "closed"
      status.value = "closed"
      write("\r\n[错误] 无法建立 WebSocket 连接\r\n")
    }
  }
  ws.onclose = () => {
    if (phase === "ready") {
      phase = "closed"
      status.value = "closed"
      write("\r\n[连接已断开]\r\n")
    } else if (phase === "connecting") {
      phase = "closed"
      status.value = "closed"
      write("\r\n[连接已关闭]\r\n")
    }
  }
}

function handleHostkeyAnswer(answer: string) {
  const yes = /^(y|yes)$/i.test(answer.trim())
  write("\r\n")
  if (!yes) {
    phase = "closed"
    status.value = "closed"
    write("[已取消]\r\n")
    return
  }
  connect(pendingTrust, pendingReplace)
}

function handleLoginData(data: string) {
  for (const ch of data) {
    if (ch === "\r" || ch === "\n") {
      write("\r\n")
      if (phase === "username") {
        if (!line.trim()) {
          write("login as: ")
          continue
        }
        username = line.trim()
        line = ""
        if (usePrivateKey && privateKey.value) {
          connect("")
        } else {
          phase = "password"
          write("password: ")
        }
      } else if (phase === "password") {
        password = line
        line = ""
        connect("")
      } else if (phase === "hostkey") {
        const answer = line
        line = ""
        handleHostkeyAnswer(answer)
      } else if (phase === "closed") {
        promptLogin()
      }
      continue
    }
    if (ch === "\u0003") {
      write("^C\r\n")
      promptLogin()
      continue
    }
    if (ch === "\u007f" || ch === "\b") {
      if (line.length > 0) {
        line = line.slice(0, -1)
        if (phase !== "password") write("\b \b")
      }
      continue
    }
    if (ch < " ") continue
    line += ch
    if (phase !== "password") write(ch)
  }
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
    theme: { background: "#0b0d12", foreground: "#e5e7eb" },
  })
  fitAddon = new FitCtor()
  if (term.loadAddon) term.loadAddon(fitAddon)
  await nextTick()
  term.open?.(terminalEl.value as HTMLElement)
  term.onData((data) => {
    if (phase === "ready") {
      if (ws?.readyState === WebSocket.OPEN) ws.send(encoder.encode(data))
      return
    }
    handleLoginData(data)
  })
  term.onResize(({ cols, rows }) => {
    if (phase === "ready") sendJSON({ type: "resize", cols, rows })
  })
  resizeHandler = () => fitAddon?.fit()
  window.addEventListener("resize", resizeHandler)
  fitAddon.fit()
  write("PureTun SSH\r\n")
}

function reconnectOrDisconnect() {
  if (phase === "ready") {
    sendJSON({ type: "close" })
    ws?.close()
    return
  }
  promptLogin()
}

function openKeyPanel() {
  keyPanelOpen.value = true
}

function applyPrivateKey() {
  const key = privateKey.value.trim()
  if (!key) return
  usePrivateKey = true
  privateKey.value = key
  keyPanelOpen.value = false
  write("\r\n已加载临时私钥（仅本次会话内存）。\r\n")
  promptLogin()
}

function clearPrivateKey() {
  usePrivateKey = false
  privateKey.value = ""
}

function leave() {
  ws?.close()
  router.push("/mappings")
}

onMounted(async () => {
  await mountTerminal()
  await loadMapping()
  if (mapping.value?.protocol === "ssh" && mapping.value.online) promptLogin()
  else {
    phase = "closed"
    status.value = "closed"
  }
  term?.focus?.()
})

onBeforeUnmount(() => {
  if (resizeHandler) window.removeEventListener("resize", resizeHandler)
  ws?.close()
  fitAddon?.dispose?.()
  term?.dispose?.()
})
</script>

<template>
  <div class="fixed inset-0 overflow-hidden bg-[#0b0d12]">
    <div ref="terminalEl" class="h-full w-full" />

    <div class="pointer-events-none fixed right-3 top-3 z-10">
      <div class="pointer-events-auto flex items-center gap-1 rounded-lg border border-white/10 bg-black/55 p-1 text-xs text-neutral-200 opacity-60 shadow-lg backdrop-blur transition-opacity hover:opacity-100">
        <span class="px-2 text-[11px] text-neutral-400">{{ mapping?.name || "SSH" }}</span>
        <button
          type="button"
          class="rounded-md px-2 py-1 hover:bg-white/10"
          @click="reconnectOrDisconnect"
        >
          {{ phase === "ready" ? "断开" : confirmLabel }}
        </button>
        <button v-if="phase !== 'ready'" type="button" class="rounded-md px-2 py-1 hover:bg-white/10" @click="openKeyPanel">私钥</button>
        <button type="button" class="rounded-md px-2 py-1 hover:bg-white/10" @click="leave">退出</button>
      </div>
    </div>

    <div v-if="keyPanelOpen" class="fixed inset-0 z-20 flex items-center justify-center bg-black/60 p-4">
      <div class="w-full max-w-lg rounded-xl border border-white/10 bg-neutral-950/95 p-4 text-neutral-100 shadow-2xl">
        <div class="flex items-center justify-between">
          <h2 class="text-sm font-semibold">临时私钥登录</h2>
          <button type="button" class="text-xs text-neutral-400 hover:text-white" @click="keyPanelOpen = false">关闭</button>
        </div>
        <p class="mt-1 text-xs text-neutral-400">私钥仅用于本次连接，不写入数据库、日志或浏览器持久存储。加载后输入 login as 即用私钥认证。</p>
        <textarea
          v-model="privateKey"
          rows="6"
          class="mt-2 w-full rounded-md border border-white/15 bg-black/50 p-2 font-mono text-xs text-neutral-100 focus:border-blue-500 focus:outline-none"
          placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
        />
        <div class="mt-3 flex justify-end gap-2">
          <button type="button" class="rounded-md border border-white/15 px-3 py-1.5 text-xs text-neutral-300 hover:bg-white/10" @click="keyPanelOpen = false">取消</button>
          <button type="button" class="rounded-md bg-blue-600 px-3 py-1.5 text-xs font-medium text-white hover:bg-blue-500" @click="applyPrivateKey">加载私钥</button>
        </div>
      </div>
    </div>
  </div>
</template>
