<script setup lang="ts">
import { computed, onMounted, ref } from "vue"
import { useRouter } from "vue-router"
import { ArrowUpRight, ExternalLink, RefreshCw } from "lucide-vue-next"
import { api, ApiError, type MappingCard } from "@/lib/api"
import { state } from "@/lib/session"
import { refreshPwaManifest } from "@/lib/pwa"

const router = useRouter()
const mappings = ref<MappingCard[]>([])
const error = ref("")
const loading = ref(false)

async function load() {
  loading.value = true
  error.value = ""
  try {
    mappings.value = (await api.get<{ mappings: MappingCard[] }>("/api/mappings")).mappings ?? []
    refreshPwaManifest(mappings.value.filter((m) => m.protocol === "http" && m.enabled && m.subdomain).map((m) => m.subdomain).sort().join(","))
  } catch (err) {
    error.value = err instanceof ApiError ? err.message : "读取映射失败"
  } finally {
    loading.value = false
  }
}

const online = computed(() => mappings.value.filter((m) => m.enabled && m.online))
const groups = computed(() => {
  const map = new Map<string, MappingCard[]>()
  for (const m of online.value) {
    const key = m.group || "未分组"
    if (!map.has(key)) map.set(key, [])
    map.get(key)!.push(m)
  }
  return [...map.entries()].map(([name, items]) => ({ name, items }))
})
const quota = computed(() => state.me?.quotas)


function openHref(m: MappingCard): string | undefined {
  return m.url || m.web_path || undefined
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

onMounted(load)
</script>

<template>
  <div class="space-y-4">
    <div class="hidden justify-end sm:flex">
      <button type="button" class="flex items-center gap-1 text-xs text-neutral-500 hover:text-neutral-900 dark:hover:text-neutral-100" @click="load">
        <RefreshCw class="h-3.5 w-3.5" :class="loading ? 'animate-spin' : ''" /> 刷新
      </button>
    </div>

    <!-- 移动端第二行浮动：在线/配额卡片 -->
    <div class="sticky top-14 z-20 -mx-4 no-scrollbar overflow-x-auto bg-neutral-50/95 px-4 py-2 backdrop-blur dark:bg-neutral-950/95 sm:static sm:mx-0 sm:overflow-visible sm:bg-transparent sm:p-0 sm:backdrop-blur-none">
      <div class="flex gap-2 sm:grid sm:grid-cols-4 sm:gap-3">
        <div class="w-[9.5rem] shrink-0 rounded-xl border border-neutral-200 bg-white p-3 shadow-sm dark:border-neutral-800 dark:bg-neutral-900 sm:w-auto">
          <p class="text-[11px] text-neutral-500">在线映射</p>
          <p class="mt-1 text-xl font-semibold">{{ online.length }}</p>
          <p class="text-[10px] text-neutral-500">共 {{ mappings.length }} 个</p>
        </div>
        <div class="w-[9.5rem] shrink-0 rounded-xl border border-neutral-200 bg-white p-3 shadow-sm dark:border-neutral-800 dark:bg-neutral-900 sm:w-auto">
          <p class="text-[11px] text-neutral-500">映射配额</p>
          <p class="mt-1 text-xl font-semibold">{{ quota?.max_mappings ?? "-" }}</p>
          <p class="text-[10px] text-neutral-500">可用 {{ Math.max(0, (quota?.max_mappings ?? 0) - mappings.length) }}</p>
        </div>
        <div class="w-[9.5rem] shrink-0 rounded-xl border border-neutral-200 bg-white p-3 shadow-sm dark:border-neutral-800 dark:bg-neutral-900 sm:w-auto">
          <p class="text-[11px] text-neutral-500">并发连接</p>
          <p class="mt-1 text-xl font-semibold">{{ quota?.max_connections ?? "-" }}</p>
          <p class="text-[10px] text-neutral-500">上限</p>
        </div>
        <div class="w-[9.5rem] shrink-0 rounded-xl border border-neutral-200 bg-white p-3 shadow-sm dark:border-neutral-800 dark:bg-neutral-900 sm:w-auto">
          <p class="text-[11px] text-neutral-500">协议权限</p>
          <p class="mt-1 flex flex-wrap gap-1 text-[11px]">
            <span class="rounded bg-neutral-100 px-1.5 py-0.5 dark:bg-neutral-800">HTTP {{ quota?.allow_http ? "开" : "关" }}</span>
            <span class="rounded bg-neutral-100 px-1.5 py-0.5 dark:bg-neutral-800">TCP {{ quota?.allow_tcp ? "开" : "关" }}</span>
          </p>
          <p class="text-[10px] text-neutral-500">{{ state.me?.subdomain_prefix ? `前缀 ${state.me.subdomain_prefix}` : "未设前缀" }}</p>
        </div>
      </div>
    </div>

    <p v-if="error" class="rounded-lg border border-red-200 bg-red-50 p-3 text-sm text-red-700 dark:border-red-900 dark:bg-red-950 dark:text-red-200">{{ error }}</p>

    <div v-if="loading && !mappings.length" class="py-12 text-center text-sm text-neutral-500">加载中…</div>
    <div v-else-if="!online.length" class="rounded-xl border border-dashed border-neutral-300 p-10 text-center dark:border-neutral-700">
      <p class="text-sm text-neutral-500">当前没有在线映射。</p>
      <button type="button" class="mt-3 text-sm text-blue-600 hover:underline dark:text-blue-400" @click="router.push('/mappings')">去映射页面建立隧道</button>
    </div>

    <section v-for="group in groups" :key="group.name" class="space-y-2">
      <div class="flex items-center justify-between">
        <h2 class="text-sm font-medium text-neutral-500">{{ group.name }}</h2>
        <span class="text-xs text-neutral-400">{{ group.items.length }} 在线</span>
      </div>
      <div class="grid gap-2 sm:grid-cols-2">
        <component
          :is="m.url || m.web_path ? 'a' : 'div'"
          v-for="m in group.items"
          :key="m.id"
          :href="openHref(m)"
          :target="openHref(m) ? '_blank' : undefined"
          :rel="openHref(m) ? 'noopener' : undefined"
          class="group flex w-full items-center justify-between gap-3 rounded-xl border border-neutral-200 bg-white p-3 text-left transition-colors hover:border-blue-400 hover:bg-blue-50/40 dark:border-neutral-800 dark:bg-neutral-900 dark:hover:border-blue-700 dark:hover:bg-blue-950/30"
        >
          <div class="min-w-0">
            <div class="flex items-center gap-2">
              <span class="truncate font-medium">{{ m.name }}</span>
              <span class="rounded px-1.5 py-0.5 text-[10px] font-medium uppercase tracking-wide" :class="protocolClass(m.protocol)">{{ m.protocol }}</span>
            </div>
            <p class="mt-0.5 truncate font-mono text-[11px] text-neutral-500">{{ m.url || (m.protocol === "tcp" && m.tcp_access === "ssh" ? "SSH 本地转发" : m.public_address) || m.web_path || "Web-only" }}</p>
          </div>
          <ArrowUpRight v-if="m.url || m.web_path" class="h-4 w-4 shrink-0 text-neutral-400 group-hover:text-blue-600 dark:group-hover:text-blue-400" />
        </component>
      </div>
    </section>

    <p class="hidden pt-2 text-xs text-neutral-400 sm:block">仅显示当前在线且启用的映射。<ExternalLink class="inline h-3 w-3" /> 点击卡片在新标签页打开。</p>
  </div>
</template>
