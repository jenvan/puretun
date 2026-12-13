<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue"
import { useRoute, useRouter } from "vue-router"
import { api, ApiError, type MappingCard } from "@/lib/api"

const route = useRoute()
const router = useRouter()
const mapping = ref<MappingCard | null>(null)
const error = ref("")
const status = ref<"idle" | "connecting" | "connected" | "closed">("idle")
const username = ref("")
const password = ref("")
const cert = ref<{ fingerprint: string; subject: string; issuer: string; not_after: string; known: boolean; changed: boolean } | null>(null)
const certConfirmed = ref(false)
const screen = ref<HTMLElement | null>(null)
const panelOpen = ref(true)
let ui: any = null
let session: any = null
let component: any = null
let rdpModule: any = null

const title = computed(() => mapping.value?.name || "RDP")

watch(
  title,
  (value) => {
    document.title = `${value} · RDP - PureTun`
  },
  { immediate: true },
)

async function loadMapping() {
  try {
    const resp = await api.get<{ mappings: MappingCard[] }>("/api/mappings")
    mapping.value = (resp.mappings ?? []).find((m) => m.id === route.params.id) ?? null
    if (!mapping.value) error.value = "映射不存在或无权限"
    else if (mapping.value.protocol !== "rdp") error.value = "该映射不是 RDP 类型"
    else if (!mapping.value.online) error.value = "映射离线，请先在客户端建立隧道"
    else await probeCert()
  } catch (err) {
    error.value = err instanceof ApiError ? err.message : "读取映射失败"
  }
}

async function probeCert() {
  if (!mapping.value) return
  try {
    cert.value = await api.get(`/api/mappings/${mapping.value.id}/rdp-certificate`)
    certConfirmed.value = !!cert.value && cert.value.known && !cert.value.changed
  } catch (err) {
    cert.value = null
    error.value = err instanceof ApiError ? err.message : "无法探测 RDP 目标证书"
  }
}

async function initIronRDP() {
  const rdpPath = "/vendor/rdp/iron-remote-desktop-rdp.js"
  const basePath = "/vendor/rdp/iron-remote-desktop.js"
  rdpModule = await import(/* @vite-ignore */ rdpPath)
  await import(/* @vite-ignore */ basePath)
  await rdpModule.init("WARN")
  component = document.createElement("iron-remote-desktop")
  component.setAttribute("scale", "fit")
  component.setAttribute("flexcenter", "true")
  const ready = new Promise<void>((resolve) => {
    component.addEventListener("ready", (event: any) => {
      ui = event.detail.irgUserInteraction
      ui.setVisibility(true)
      resolve()
    }, { once: true })
  })
  component.module = rdpModule.Backend
  await nextTick()
  screen.value?.appendChild(component)
  await ready
}

function splitUser(raw: string): { username: string; domain: string } {
  const value = raw.trim()
  const slash = value.indexOf("\\")
  if (slash > 0) return { username: value.slice(slash + 1), domain: value.slice(0, slash) }
  const at = value.indexOf("@")
  if (at > 0) return { username: value.slice(0, at), domain: value.slice(at + 1) }
  return { username: value, domain: "" }
}

function describeError(err: any): string {
  if (!err) return "未知错误"
  if (typeof err === "string") return err
  const parts: string[] = []
  try {
    if (typeof err.backtrace === "function") {
      const bt = err.backtrace()
      if (bt) parts.push(String(bt))
    }
  } catch {}
  try {
    if (typeof err.rdcleanpathDetails === "function") {
      const detail = err.rdcleanpathDetails()
      if (detail != null) parts.push("RDCleanPath: " + String(detail))
    }
  } catch {}
  if (!parts.length && err.message) parts.push(String(err.message))
  if (!parts.length) parts.push("连接失败；RDCleanPath 不携带文字原因，请查看服务端审计与日志")
  return parts.join("\n")
}

async function connect() {
  if (!mapping.value || !cert.value) return
  if (!certConfirmed.value) {
    error.value = "请先确认目标证书指纹"
    return
  }
  error.value = ""
  panelOpen.value = true
  status.value = "connecting"
  try {
    if (!ui) await initIronRDP()
    const scheme = location.protocol === "https:" ? "wss" : "ws"
    const trust = encodeURIComponent(cert.value.fingerprint)
    const replace = cert.value.changed ? "&replace=1" : ""
    const proxy = `${scheme}://${location.host}/api/ws/rdp/${mapping.value.id}?trust=${trust}${replace}`
    const { username: user, domain } = splitUser(username.value)
    const width = Math.max(1024, Math.round(screen.value?.clientWidth || window.innerWidth))
    const height = Math.max(600, Math.round(screen.value?.clientHeight || window.innerHeight))
    const builder = ui.configBuilder()
      .withUsername(user)
      .withPassword(password.value)
      .withDestination(`${mapping.value.target_host || "127.0.0.1"}:${mapping.value.target_port || 3389}`)
      .withProxyAddress(proxy)
      .withAuthToken("puretun")
      .withDesktopSize({ width, height })
    if (domain) builder.withServerDomain(domain)
    session = await ui.connect(builder.build())
    status.value = "connected"
    panelOpen.value = false
    await session.run()
  } catch (err) {
    status.value = "closed"
    panelOpen.value = true
    error.value = describeError(err)
  } finally {
    password.value = ""
  }
}

function disconnect() {
  try {
    session?.close?.()
  } catch {}
  status.value = "closed"
  panelOpen.value = true
}

function goFullscreen() {
  document.documentElement.requestFullscreen?.().catch(() => {})
}

function leave() {
  disconnect()
  router.push("/mappings")
}

onMounted(loadMapping)
onBeforeUnmount(() => {
  try {
    session?.close?.()
  } catch {}
  component?.remove?.()
})
</script>

<template>
  <div class="fixed inset-0 overflow-hidden bg-black">
    <div ref="screen" class="h-full w-full" />

    <div class="pointer-events-none fixed right-3 top-3 z-20">
      <div class="pointer-events-auto flex items-center gap-1 rounded-lg border border-white/10 bg-black/55 p-1 text-xs text-neutral-200 opacity-60 shadow-lg backdrop-blur transition-opacity hover:opacity-100">
        <span class="px-2 text-[11px] text-neutral-400">{{ title }}</span>
        <button v-if="status === 'connected'" type="button" class="rounded-md px-2 py-1 hover:bg-white/10" @click="goFullscreen">全屏</button>
        <button v-if="status === 'connected'" type="button" class="rounded-md px-2 py-1 hover:bg-white/10" @click="disconnect">断开</button>
        <button v-else type="button" class="rounded-md px-2 py-1 hover:bg-white/10" @click="panelOpen = !panelOpen">登录</button>
        <button type="button" class="rounded-md px-2 py-1 hover:bg-white/10" @click="leave">退出</button>
      </div>
    </div>

    <div v-if="panelOpen" class="fixed inset-0 z-10 flex items-center justify-center overflow-y-auto bg-black/50 p-4">
      <div class="w-full max-w-md rounded-xl border border-white/10 bg-neutral-950/90 p-4 text-neutral-100 shadow-2xl backdrop-blur">
        <div class="flex items-start justify-between gap-3">
          <div>
            <h1 class="text-base font-semibold">{{ title }} · RDP</h1>
            <p class="mt-0.5 text-xs text-neutral-400">
              目标 {{ mapping?.target_host || "由客户端决定" }}:{{ mapping?.target_port || "-" }}
              <span class="ml-1 text-neutral-400">NLA 本地账号</span>
            </p>
          </div>
          <button v-if="status === 'connected'" type="button" class="text-xs text-neutral-400 hover:text-white" @click="panelOpen = false">收起</button>
        </div>

        <p v-if="error" class="mt-3 whitespace-pre-wrap rounded-md border border-red-900/60 bg-red-950/50 p-2 text-xs text-red-200">{{ error }}</p>

        <div class="mt-3 rounded-md border border-white/10 bg-white/5 p-2">
          <p class="text-[11px] uppercase tracking-wide text-neutral-400">目标证书</p>
          <p v-if="!cert" class="mt-1 text-xs text-neutral-400">尚未获取；映射离线或目标不可达时无法探测。</p>
          <template v-else>
            <p class="mt-1 break-all font-mono text-[11px] text-neutral-200">{{ cert.fingerprint }}</p>
            <p class="mt-1 text-[11px] text-neutral-400">{{ cert.subject }} · 到期 {{ new Date(cert.not_after).toLocaleString() }}</p>
            <p v-if="cert.changed" class="mt-1 text-[11px] text-red-300">证书已变化，需重新确认</p>
            <p v-else-if="!cert.known" class="mt-1 text-[11px] text-amber-300">首次连接，需确认</p>
            <p v-else class="mt-1 text-[11px] text-emerald-300">已确认</p>
            <label class="mt-2 flex items-center gap-2 text-[11px] text-neutral-300">
              <input v-model="certConfirmed" type="checkbox" class="h-3.5 w-3.5" />
              我已核对指纹{{ cert.changed ? "，并确认替换" : "" }}
            </label>
          </template>
        </div>

        <form class="mt-3 space-y-2" @submit.prevent="connect">
          <input
            v-model="username"
            required
            autocomplete="off"
            placeholder="用户名 / DOMAIN\\user"
            class="h-9 w-full rounded-md border border-white/15 bg-black/40 px-2 text-sm text-white placeholder:text-neutral-500 focus:border-blue-500 focus:outline-none"
          />
          <input
            v-model="password"
            type="password"
            autocomplete="off"
            placeholder="密码"
            class="h-9 w-full rounded-md border border-white/15 bg-black/40 px-2 text-sm text-white placeholder:text-neutral-500 focus:border-blue-500 focus:outline-none"
          />
          <button
            type="submit"
            :disabled="!mapping?.online || !cert || status === 'connecting'"
            class="h-9 w-full rounded-md bg-blue-600 text-sm font-medium text-white hover:bg-blue-500 disabled:cursor-not-allowed disabled:opacity-50"
          >
            {{ status === "connecting" ? "连接中…" : "连接桌面" }}
          </button>
        </form>
      </div>
    </div>
  </div>
</template>
