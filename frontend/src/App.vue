<script setup lang="ts">
import { computed, ref, watch } from "vue"
import { useRoute, useRouter } from "vue-router"
import { Download, Home, Map, Moon, Settings, Shield, Sun } from "lucide-vue-next"
import { logout, state } from "@/lib/session"
import BrandLogo from "@/components/BrandLogo.vue"
import { setManifestToken, usePwaInstall } from "@/lib/pwa"
import { currentTheme, toggleTheme } from "@/lib/theme"
import { isMarketingHost } from "@/lib/marketing"

const route = useRoute()
const router = useRouter()
const theme = ref(currentTheme())
const signedIn = computed(() => !!state.me && !state.me.pending_totp)
const marketingHost = computed(() => isMarketingHost())
const bare = computed(
  () =>
    route.meta.fullscreen === true ||
    route.meta.admin === true ||
    route.meta.bare === true ||
    (marketingHost.value && route.name === "home" && !signedIn.value),
)
const isAdmin = computed(() => state.me?.role === "admin")
const { canInstall, install } = usePwaInstall()

watch(
  [() => state.me, () => state.loaded],
  ([me, loaded]) => {
    // 首屏 HTML 已由服务端注入带票据的 manifest；认证状态未加载前不要先改回静态 manifest。
    if (!loaded) return
    setManifestToken(me?.pwa_manifest_token)
  },
  { immediate: true },
)

function switchTheme() {
  theme.value = toggleTheme()
}
async function signOut() {
  await logout()
  await router.push(marketingHost.value ? { name: "home" } : { name: "login" })
}

const userNav = [
  { to: "/", label: "首页", icon: Home },
  { to: "/mappings", label: "映射", icon: Map },
  { to: "/settings", label: "设置", icon: Settings },
]
</script>

<template>
  <RouterView v-if="bare" />

  <div v-else class="min-h-screen bg-neutral-50 text-neutral-900 dark:bg-neutral-950 dark:text-neutral-100">
    <header class="sticky top-0 z-30 border-b border-neutral-200/80 bg-white/90 backdrop-blur dark:border-neutral-800/80 dark:bg-neutral-950/90">
      <div class="mx-auto flex h-14 max-w-6xl items-center justify-between gap-4 px-4">
        <div class="flex min-w-0 items-center gap-7">
          <RouterLink to="/" class="shrink-0"><BrandLogo :size="26" /></RouterLink>
          <nav v-if="signedIn" class="hidden items-center gap-6 text-sm sm:flex">
            <RouterLink
              v-for="item in userNav"
              :key="item.to"
              :to="item.to"
              class="border-b-2 border-transparent py-[1.05rem] text-neutral-500 transition-colors hover:text-neutral-900 dark:text-neutral-400 dark:hover:text-neutral-100"
              exact-active-class="!border-blue-600 !text-neutral-900 dark:!text-neutral-100"
            >
              {{ item.label }}
            </RouterLink>
            <RouterLink
              v-if="isAdmin"
              to="/admin"
              class="flex items-center gap-1 border-b-2 border-transparent py-[1.05rem] text-neutral-500 transition-colors hover:text-neutral-900 dark:text-neutral-400 dark:hover:text-neutral-100"
              exact-active-class="!border-blue-600 !text-neutral-900 dark:!text-neutral-100"
            >
              <Shield class="h-3.5 w-3.5" /> 管理
            </RouterLink>
          </nav>
        </div>
        <div class="flex items-center gap-3 text-sm">
          <button
            v-if="canInstall"
            type="button"
            class="hidden text-neutral-500 hover:text-neutral-900 sm:inline-flex dark:text-neutral-400 dark:hover:text-neutral-100"
            aria-label="安装 PureTun 应用"
            title="安装 PureTun 应用"
            @click="install"
          >
            <Download class="h-4 w-4" />
          </button>
          <button
            type="button"
            class="text-neutral-500 hover:text-neutral-900 dark:text-neutral-400 dark:hover:text-neutral-100"
            :aria-label="theme === 'dark' ? '切换到浅色主题' : '切换到深色主题'"
            @click="switchTheme"
          >
            <Sun v-if="theme === 'dark'" class="h-4 w-4" />
            <Moon v-else class="h-4 w-4" />
          </button>
          <span v-if="signedIn" class="max-w-24 truncate text-xs text-neutral-500 sm:max-w-32">{{ state.me?.username }}</span>
          <button
            v-if="signedIn"
            type="button"
            class="text-xs text-neutral-500 hover:text-neutral-900 dark:hover:text-neutral-100"
            @click="signOut"
          >
            退出
          </button>
        </div>
      </div>
    </header>

    <main class="mx-auto max-w-6xl px-4 py-4 pb-24 sm:py-6 sm:pb-8">
      <RouterView />
    </main>

    <nav v-if="signedIn" class="fixed inset-x-0 bottom-0 z-30 border-t border-neutral-200 bg-white/95 backdrop-blur sm:hidden dark:border-neutral-800 dark:bg-neutral-950/95">
      <div class="mx-auto flex max-w-md items-stretch justify-around px-2 py-1.5 text-xs">
        <RouterLink
          v-for="item in userNav"
          :key="item.to"
          :to="item.to"
          class="flex flex-1 flex-col items-center gap-1 rounded-lg py-1.5 text-neutral-500"
          exact-active-class="text-blue-600 dark:text-blue-400"
        >
          <component :is="item.icon" class="h-5 w-5" />
          {{ item.label }}
        </RouterLink>
        <RouterLink
          v-if="isAdmin"
          to="/admin"
          class="flex flex-1 flex-col items-center gap-1 rounded-lg py-1.5 text-neutral-500"
          active-class="text-blue-600 dark:text-blue-400"
        >
          <Shield class="h-5 w-5" />
          管理
        </RouterLink>
      </div>
    </nav>
  </div>
</template>
