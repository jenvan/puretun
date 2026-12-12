<script setup lang="ts">
import { computed } from "vue"
import { useRouter } from "vue-router"
import { logout, state } from "@/lib/session"
import Button from "@/components/ui/Button.vue"

const router = useRouter()
const signedIn = computed(() => !!state.me && !state.me.pending_totp)

async function signOut() {
  await logout()
  await router.push({ name: "login" })
}
</script>

<template>
  <div class="min-h-screen">
    <header class="border-b border-neutral-200 bg-white/80 backdrop-blur dark:border-neutral-800 dark:bg-neutral-950/80">
      <div class="mx-auto flex h-14 max-w-5xl items-center justify-between px-4">
        <div class="flex items-center gap-6">
          <RouterLink to="/" class="text-base font-semibold tracking-tight">PureTun</RouterLink>
          <nav v-if="signedIn" class="flex items-center gap-1 text-sm">
            <RouterLink class="rounded-md px-3 py-1.5 hover:bg-neutral-100 dark:hover:bg-neutral-800" to="/">面板</RouterLink>
            <RouterLink v-if="state.me?.role === 'admin'" class="rounded-md px-3 py-1.5 hover:bg-neutral-100 dark:hover:bg-neutral-800" to="/admin">管理</RouterLink>
            <RouterLink class="rounded-md px-3 py-1.5 hover:bg-neutral-100 dark:hover:bg-neutral-800" to="/mappings">映射</RouterLink>
            <RouterLink class="rounded-md px-3 py-1.5 hover:bg-neutral-100 dark:hover:bg-neutral-800" to="/settings">个人中心</RouterLink>
          </nav>
        </div>
        <div v-if="signedIn" class="flex items-center gap-3 text-sm">
          <span class="text-neutral-500">{{ state.me?.username }}</span>
          <Button variant="outline" size="sm" @click="signOut">退出</Button>
        </div>
      </div>
    </header>
    <main class="mx-auto max-w-5xl px-4 py-8">
      <RouterView />
    </main>
  </div>
</template>
