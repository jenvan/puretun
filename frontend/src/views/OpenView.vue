<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue"
import { useRoute } from "vue-router"
import { api, ApiError, type MappingCard } from "@/lib/api"

const route = useRoute()
const error = ref("")
const target = ref("")
const mapping = ref<MappingCard | null>(null)

watch(
  mapping,
  (m) => {
    document.title = m?.name ? `${m.name} · HTTP - PureTun` : "正在打开 · PureTun"
  },
  { immediate: true },
)

onMounted(async () => {
  try {
    const resp = await api.get<{ mappings: MappingCard[] }>("/api/mappings")
    mapping.value = (resp.mappings ?? []).find((m) => m.id === route.params.id) ?? null
    if (!mapping.value) {
      error.value = "映射不存在或无权限"
      return
    }
    if (mapping.value.protocol !== "http" || !mapping.value.url) {
      error.value = "该映射不是 HTTP 类型，或尚未分配访问地址"
      return
    }
    target.value = mapping.value.url
    await nextTick()
    window.location.replace(target.value)
  } catch (err) {
    error.value = err instanceof ApiError ? err.message : "读取映射失败"
  }
})

onBeforeUnmount(() => {
  document.title = "PureTun"
})
</script>

<template>
  <div class="flex min-h-screen items-center justify-center bg-neutral-950 px-6 text-neutral-100">
    <div class="w-full max-w-md rounded-2xl border border-neutral-800 bg-neutral-900 p-6 text-center">
      <template v-if="!error">
        <p class="text-sm text-neutral-400">正在打开</p>
        <p class="mt-1 truncate text-base font-medium">{{ mapping?.name || "HTTP 服务" }}</p>
        <div class="mx-auto mt-5 h-1 w-24 overflow-hidden rounded-full bg-neutral-800">
          <div class="h-full w-1/2 animate-pulse rounded-full bg-blue-500" />
        </div>
      </template>
      <template v-else>
        <p class="text-sm text-red-300">{{ error }}</p>
        <a v-if="target" :href="target" class="mt-4 inline-block text-sm text-blue-400 hover:underline">直接打开服务</a>
      </template>
    </div>
  </div>
</template>
