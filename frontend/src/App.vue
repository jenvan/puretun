<script setup lang="ts">
import { computed, ref } from "vue"
import { useRoute, useRouter } from "vue-router"
import { Moon, Sun } from "lucide-vue-next"
import { logout, state } from "@/lib/session"
import { currentTheme, toggleTheme } from "@/lib/theme"
import Button from "@/components/ui/Button.vue"

const router = useRouter()
const route = useRoute()
const bare = computed(() => route.meta.fullscreen === true)
const signedIn = computed(() => !!state.me && !state.me.pending_totp)
const theme = ref(currentTheme())
function switchTheme() {
  theme.value = toggleTheme()
}

async function signOut() {
  await logout()
  await router.push({ name: "login" })
}
</script>

<template>
  <RouterView v-if="bare" />
  <div v-else class="min-h-screen">
    <header class="border-b border-neutral-200 bg-white/80 backdrop-blur dark:border-neutral-800 dark:bg-neutral-950/80">
      <div class="mx-auto flex max-w-5xl flex-wrap items-center justify-between gap-2 px-4 py-2 sm:h-14 sm:flex-nowrap sm:py-0">
        <div class="flex min-w-0 items-center gap-3 sm:gap-6">
          <RouterLink to="/" class="shrink-0 text-base font-semibold tracking-tight">PureTun</RouterLink>
          <nav v-if="signedIn" class="flex items-center gap-1 overflow-x-auto text-sm">
            <RouterLink class="rounded-md px-3 py-1.5 hover:bg-neutral-100 dark:hover:bg-neutral-800" to="/">面板</RouterLink>
            <RouterLink v-if="state.me?.role === 'admin'" class="rounded-md px-3 py-1.5 hover:bg-neutral-100 dark:hover:bg-neutral-800" to="/admin">管理</RouterLink>
            <RouterLink class="rounded-md px-3 py-1.5 hover:bg-neutral-100 dark:hover:bg-neutral-800" to="/mappings">映射</RouterLink>
            <RouterLink class="rounded-md px-3 py-1.5 hover:bg-neutral-100 dark:hover:bg-neutral-800" to="/settings">个人中心</RouterLink>
          </nav>
        </div>
        <div class="flex items-center gap-2 text-sm">
          <button
            type="button"
            class="inline-flex items-center gap-1 rounded-md border border-neutral-300 px-2 py-1.5 text-xs text-neutral-600 hover:bg-neutral-100 dark:border-neutral-700 dark:text-neutral-300 dark:hover:bg-neutral-800"
            :aria-label="theme === 'dark' ? '切换到浅色主题' : '切换到深色主题'"
            @click="switchTheme"
          >
            <Sun v-if="theme === 'dark'" class="h-3.5 w-3.5" />
            <Moon v-else class="h-3.5 w-3.5" />
            <span class="hidden sm:inline">{{ theme === "dark" ? "浅色" : "深色" }}</span>
          </button>
          <span v-if="signedIn" class="hidden text-neutral-500 sm:inline">{{ state.me?.username }}</span>
          <Button v-if="signedIn" variant="outline" size="sm" @click="signOut">退出</Button>
        </div>
      </div>
    </header>
    <main class="mx-auto max-w-5xl px-4 py-8">
      <RouterView />
    </main>
  </div>
</template>
