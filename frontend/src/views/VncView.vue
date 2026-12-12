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
const error = ref("")
const loading = ref(true)
const status = ref<"idle" | "connecting" | "connected" | "closed">("idle")
const password = ref("")
const clipboard = ref("")
const viewport = ref<HTMLElement | null>(null)
const scale = ref(true)
let rfb: any = null

const title = computed(() => mapping.value ? `${mapping.value.name} · VNC` : "VNC")

async function loadMapping() {
  loading.value = true
  try {
    const resp = await api.get<{ mappings: MappingCard[] }>("/api/mappings")
    mapping.value = (resp.mappings ?? []).find((m) => m.id === route.params.id) ?? null
    if (!mapping.value) error.value = "映射不存在或无权限"
    else if (mapping.value.protocol !== "vnc") error.value = "该映射不是 VNC 类型"
    else if (!mapping.value.online) error.value = "映射离线，请先在客户端建立隧道"
  } catch (err) {
    error.value = err instanceof ApiError ? err.message : "读取映射失败"
  } finally {
    loading.value = false
  }
}

async function connect() {
  if (!mapping.value) return
  error.value = ""
  status.value = "connecting"
  try {
    const modulePath = "/vendor/novnc/core/rfb.js"
    const mod: any = await import(/* @vite-ignore */ modulePath)
    const RFB = mod.default
    const scheme = location.protocol === "https:" ? "wss" : "ws"
    const url = `${scheme}://${location.host}/api/ws/vnc/${route.params.id}`
    await nextTick()
    rfb = new RFB(viewport.value, url, { credentials: password.value ? { password: password.value } : undefined })
    rfb.scaleViewport = scale.value
    rfb.clipViewport = false
    rfb.addEventListener("connect", () => { status.value = "connected" })
    rfb.addEventListener("disconnect", (event: any) => {
      status.value = "closed"
      if (event?.detail?.clean === false) error.value = "VNC 连接已断开"
    })
    rfb.addEventListener("credentialsrequired", () => {
      error.value = "目标需要 VNC 密码，请填写后点击连接"
      status.value = "idle"
      rfb?.disconnect?.()
    })
  } catch (err) {
    error.value = err instanceof Error ? err.message : "无法加载 VNC 客户端"
    status.value = "closed"
  }
}

function toggleScale() {
  scale.value = !scale.value
  if (rfb) rfb.scaleViewport = scale.value
}

function fullscreen() {
  viewport.value?.requestFullscreen?.().catch(() => {})
}

function pasteClipboard() {
  if (clipboard.value) rfb?.clipboardPasteFrom?.(clipboard.value)
}

function disconnect() {
  rfb?.disconnect?.()
  status.value = "closed"
}

onMounted(loadMapping)
onBeforeUnmount(() => { rfb?.disconnect?.() })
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
      <div class="flex flex-wrap gap-2">
        <Button v-if="status === 'connected'" size="sm" variant="outline" @click="toggleScale">缩放：{{ scale ? "开" : "关" }}</Button>
        <Button v-if="status === 'connected'" size="sm" variant="outline" @click="fullscreen">全屏</Button>
        <Button v-if="status === 'connected'" size="sm" variant="outline" @click="disconnect">断开</Button>
        <RouterLink to="/mappings"><Button size="sm" variant="outline">返回映射</Button></RouterLink>
      </div>
    </div>

    <Alert v-if="error" tone="error">{{ error }}</Alert>

    <Card v-if="status !== 'connected'">
      <h2 class="text-base font-semibold">连接 VNC</h2>
      <p class="mt-1 text-xs text-neutral-500">VNC 认证在目标端完成，密码仅在本次会话内存中使用，不写入数据库、日志或浏览器持久存储。</p>
      <form class="mt-3 flex flex-wrap items-end gap-3" @submit.prevent="connect">
        <div class="w-64 space-y-1.5"><Label>VNC 密码（可选）</Label><Input v-model="password" type="password" autocomplete="off" /></div>
        <Button type="submit" :disabled="!mapping?.online || status === 'connecting'">{{ status === "connecting" ? "连接中…" : "连接" }}</Button>
      </form>
    </Card>

    <Card>
      <div ref="viewport" class="h-[60vh] min-h-80 w-full overflow-hidden rounded-md bg-black">
        <p v-if="status !== 'connected'" class="p-4 text-sm text-neutral-400">连接成功后在此显示远程桌面。</p>
      </div>
      <div class="mt-3 flex flex-wrap items-end gap-2">
        <div class="min-w-64 flex-1 space-y-1.5">
          <Label>显式剪贴板（发送到目标）</Label>
          <Input v-model="clipboard" placeholder="输入要粘贴到远程的文本" />
        </div>
        <Button size="sm" variant="outline" @click="pasteClipboard">发送剪贴板</Button>
      </div>
    </Card>
  </div>
</template>
