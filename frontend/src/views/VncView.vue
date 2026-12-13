<script setup lang="ts">
import { computed } from "vue"
import { useRoute } from "vue-router"

const route = useRoute()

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
    title="VNC 远程桌面"
    class="fixed inset-0 h-screen w-screen border-0 bg-black"
    allow="clipboard-read; clipboard-write; fullscreen"
  />
</template>
