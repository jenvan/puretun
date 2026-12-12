<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from "vue"
import { useRoute } from "vue-router"
import { api, ApiError, type MappingCard } from "@/lib/api"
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
const status = ref<"idle" | "connecting" | "connected" | "closed">("idle")
const username = ref("")
const password = ref("")
const cert = ref<{ fingerprint: string; subject: string; issuer: string; not_after: string; known: boolean; changed: boolean } | null>(null)
const certConfirmed = ref(false)
const screen = ref<HTMLElement | null>(null)
let ui: any = null
let session: any = null
let component: any = null
let rdpModule: any = null

const title = computed(() => mapping.value ? `${mapping.value.name} · RDP` : "RDP")

async function loadMapping() {
  loading.value = true
  try {
    const resp = await api.get<{ mappings: MappingCard[] }>("/api/mappings")
    mapping.value = (resp.mappings ?? []).find((m) => m.id === route.params.id) ?? null
    if (!mapping.value) error.value = "映射不存在或无权限"
    else if (mapping.value.protocol !== "rdp") error.value = "该映射不是 RDP 类型"
    else if (!mapping.value.online) error.value = "映射离线，请先在客户端建立隧道"
    else await probeCert()
  } catch (err) {
    error.value = err instanceof ApiError ? err.message : "读取映射失败"
  } finally {
    loading.value = false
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
  status.value = "connecting"
  try {
    if (!ui) await initIronRDP()
    const scheme = location.protocol === "https:" ? "wss" : "ws"
    const trust = encodeURIComponent(cert.value.fingerprint)
    const replace = cert.value.changed ? "&replace=1" : ""
    const proxy = `${scheme}://${location.host}/api/ws/rdp/${mapping.value.id}?trust=${trust}${replace}`
    const { username: user, domain } = splitUser(username.value)
    const builder = ui.configBuilder()
      .withUsername(user)
      .withPassword(password.value)
      .withDestination(`${mapping.value.target_host || "127.0.0.1"}:${mapping.value.target_port || 3389}`)
      .withProxyAddress(proxy)
      .withAuthToken("puretun")
      .withDesktopSize({ width: 1600, height: 900 })
    if (domain) builder.withServerDomain(domain)
    session = await ui.connect(builder.build())
    status.value = "connected"
    await session.run()
  } catch (err) {
    status.value = "closed"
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
  <div class="space-y-4">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-xl font-semibold">{{ title }}</h1>
        <p class="text-sm text-neutral-500" v-if="mapping">
          目标 {{ mapping.target_host || "由客户端决定" }}:{{ mapping.target_port || "-" }}
          <Badge :tone="mapping.online ? 'success' : 'warning'" class="ml-1">{{ mapping.online ? "在线" : "离线" }}</Badge>
          <Badge tone="warning" class="ml-1">原型支持</Badge>
        </p>
      </div>
      <div class="flex flex-wrap gap-2">
        <Button v-if="status === 'connected'" size="sm" variant="outline" @click="disconnect">断开</Button>
        <RouterLink to="/mappings"><Button size="sm" variant="outline">返回映射</Button></RouterLink>
      </div>
    </div>

    <Alert v-if="error" tone="error">{{ error }}</Alert>

    <Card v-if="status !== 'connected'">
      <h2 class="text-base font-semibold">目标证书</h2>
      <p v-if="!cert" class="mt-1 text-xs text-neutral-500">尚未获取；映射离线或目标不可达时无法探测。</p>
      <template v-else>
        <p class="mt-2 break-all font-mono text-xs">{{ cert.fingerprint }}</p>
        <p class="mt-1 text-xs text-neutral-500">{{ cert.subject }} · 颁发者 {{ cert.issuer }} · 到期 {{ new Date(cert.not_after).toLocaleString() }}</p>
        <Badge v-if="cert.changed" tone="danger" class="mt-2">证书已变化，需重新确认</Badge>
        <Badge v-else-if="!cert.known" tone="warning" class="mt-2">首次连接，需确认</Badge>
        <Badge v-else tone="success" class="mt-2">已确认</Badge>
        <label class="mt-3 flex items-center gap-2 text-xs text-neutral-600 dark:text-neutral-300">
          <input v-model="certConfirmed" type="checkbox" class="h-4 w-4" />
          我已核对目标证书指纹{{ cert.changed ? "，并确认替换" : "" }}
        </label>
      </template>
      <h2 class="mt-5 text-base font-semibold">目标凭据</h2>
      <p class="mt-1 text-xs text-neutral-500">服务端会终结目标 TLS 并转发 RDP；凭据只进入本次 CredSSP 会话，不写入数据库、日志或审计。</p>
      <form class="mt-3 grid gap-3 md:grid-cols-2" @submit.prevent="connect">
        <div class="space-y-1.5"><Label>用户名（支持 DOMAIN\\user 或 user@domain）</Label><Input v-model="username" required autocomplete="off" /></div>
        <div class="space-y-1.5"><Label>密码</Label><Input v-model="password" type="password" autocomplete="off" /></div>
        <div class="md:col-span-2">
          <Button type="submit" :disabled="!mapping?.online || !cert || status === 'connecting'">{{ status === "connecting" ? "连接中…" : "连接桌面" }}</Button>
        </div>
      </form>
    </Card>

    <Card :class="status === 'connected' ? '' : 'hidden'">
      <div ref="screen" class="h-[60vh] min-h-80 w-full overflow-hidden rounded-md bg-black" />
      <p class="mt-2 text-xs text-neutral-500">RDP 由 IronRDP WASM 在浏览器内执行；服务端终结目标 TLS 以完成 CredSSP。显示缩放由 fit 模式处理。</p>
    </Card>
  </div>
</template>
