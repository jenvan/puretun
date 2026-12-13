<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue"
import { useRoute } from "vue-router"
import { api, ApiError, type MappingCard } from "@/lib/api"

const route = useRoute()
const mapping = ref<MappingCard | null>(null)
const error = ref("")

watch(
  mapping,
  (m) => {
    document.title = m?.name ? `${m.name} · VNC - PureTun` : "VNC - PureTun"
  },
  { immediate: true },
)

async function loadMapping() {
  try {
    const resp = await api.get<{ mappings: MappingCard[] }>("/api/mappings")
    mapping.value = (resp.mappings ?? []).find((m) => m.id === route.params.id) ?? null
    if (!mapping.value) error.value = "映射不存在或无权限"
    else if (mapping.value.protocol !== "vnc") error.value = "该映射不是 VNC 类型"
  } catch (err) {
    error.value = err instanceof ApiError ? err.message : "读取映射失败"
  }
}

onMounted(loadMapping)
onBeforeUnmount(() => {
  document.title = "PureTun"
})

// 直接使用 noVNC 原生控制界面；PureTun 只负责提供同源 WebSocket 与会话鉴权。
// 支持的查询参数：ui=lite|full、resize=scale|remote、view_only、quality、compression、show_dot、reconnect。
const src = computed(() => {
  const params = new URLSearchParams()
  params.set("path", `/api/ws/vnc/${route.params.id}`)
  params.set("autoconnect", "1")
  params.set("resize", String(route.query.resize ?? "scale"))
  if (route.query.view_only !== undefined) params.set("view_only", String(route.query.view_only))
  if (route.query.quality !== undefined) params.set("quality", String(route.query.quality))
  if (route.query.compression !== undefined) params.set("compression", String(route.query.compression))
  if (route.query.show_dot !== undefined) params.set("show_dot", String(route.query.show_dot))
  params.set("reconnect", String(route.query.reconnect ?? "1"))
  const page = route.query.ui === "lite" ? "vnc_lite.html" : "vnc.html"
  return `/vendor/novnc/${page}?${params.toString()}`
})
</script>

<template>
  <iframe
    :src="src"
    :title="mapping ? `${mapping.name} VNC 远程桌面` : 'VNC 远程桌面'"
    class="fixed inset-0 h-screen w-screen border-0 bg-black"
    allow="clipboard-read; clipboard-write; fullscreen"
  />
  <p v-if="error" class="fixed inset-x-0 top-4 z-10 mx-auto w-fit rounded-md bg-red-600/90 px-3 py-1.5 text-xs text-white">{{ error }}</p>
</template>
