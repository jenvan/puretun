<script setup lang="ts">
import { computed, ref } from "vue"
import { useRoute, useRouter } from "vue-router"
import { Map, Moon, Settings, Shield, Sun } from "lucide-vue-next"
import { logout, state } from "@/lib/session"
import { currentTheme, toggleTheme } from "@/lib/theme"

const route = useRoute()
const router = useRouter()
const theme = ref(currentTheme())
const signedIn = computed(() => !!state.me && !state.me.pending_totp)
const bare = computed(() => route.meta.fullscreen === true || route.meta.admin === true || route.meta.bare === true)
const isAdmin = computed(() => state.me?.role === "admin")

function switchTheme() {
  theme.value = toggleTheme()
}

async function signOut() {
  await logout()
  await router.push({ name: "login" })
}

const userNav = [
  { to: "/mappings", label: "映射", icon: Map },
  { to: "/settings", label: "设置", icon: Settings },
]
</script>

<template>
  <RouterView v-if="bare" />

  <div v-else class="min-h-screen bg-neutral-50 text-neutral-900 dark:bg-neutral-950 dark:text-neutral-100">
    <header class="sticky top-0 z-30 border-b border-neutral-200/80 bg-white/85 backdrop-blur dark:border-neutral-800/80 dark:bg-neutral-950/85">
      <div class="mx-auto flex h-14 max-w-6xl items-center justify-between gap-3 px-4">
        <div class="flex min-w-0 items-center gap-5">
          <RouterLink to="/mappings" class="shrink-0 text-base font-semibold tracking-tight">PureTun</RouterLink>
          <nav v-if="signedIn" class="hidden items-center gap-1 text-sm sm:flex">
            <RouterLink
              v-for="item in userNav"
              :key="item.to"
              :to="item.to"
              class="rounded-md px-3 py-1.5 text-neutral-600 hover:bg-neutral-100 hover:text-neutral-900 dark:text-neutral-400 dark:hover:bg-neutral-800 dark:hover:text-neutral-100"
              active-class="bg-neutral-100 text-neutral-900 dark:bg-neutral-800 dark:text-neutral-100"
            >
              {{ item.label }}
            </RouterLink>
          </nav>
        </div>
        <div class="flex items-center gap-2 text-sm">
          <RouterLink
            v-if="isAdmin"
            to="/admin"
            class="inline-flex items-center gap-1 rounded-md border border-neutral-300 px-2.5 py-1.5 text-xs text-neutral-600 hover:bg-neutral-100 dark:border-neutral-700 dark:text-neutral-300 dark:hover:bg-neutral-800"
          >
            <Shield class="h-3.5 w-3.5" /> 管理
          </RouterLink>
          <button
            type="button"
            class="inline-flex items-center gap-1 rounded-md border border-neutral-300 px-2 py-1.5 text-xs text-neutral-600 hover:bg-neutral-100 dark:border-neutral-700 dark:text-neutral-300 dark:hover:bg-neutral-800"
            :aria-label="theme === 'dark' ? '切换到浅色主题' : '切换到深色主题'"
            @click="switchTheme"
          >
            <Sun v-if="theme === 'dark'" class="h-3.5 w-3.5" />
            <Moon v-else class="h-3.5 w-3.5" />
          </button>
          <span v-if="signedIn" class="hidden max-w-32 truncate text-neutral-500 sm:inline">{{ state.me?.username }}</span>
          <button
            v-if="signedIn"
            type="button"
            class="rounded-md px-2 py-1.5 text-xs text-neutral-500 hover:bg-neutral-100 hover:text-neutral-900 dark:hover:bg-neutral-800 dark:hover:text-neutral-100"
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
          active-class="text-blue-600 dark:text-blue-400"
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
