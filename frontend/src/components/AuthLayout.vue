<script setup lang="ts">
import { ref } from "vue"
import { Moon, Sun } from "lucide-vue-next"
import BrandLogo from "@/components/BrandLogo.vue"
import { currentTheme, toggleTheme } from "@/lib/theme"

const theme = ref(currentTheme())
function switchTheme() {
  theme.value = toggleTheme()
}
</script>

<template>
  <div class="relative min-h-screen overflow-hidden bg-[#f5f7fb] text-neutral-900 dark:bg-[#070b12] dark:text-neutral-100">
    <div class="pointer-events-none absolute -left-40 top-0 h-96 w-96 rounded-full bg-blue-300/25 blur-3xl dark:bg-blue-600/10" />
    <div class="pointer-events-none absolute -bottom-40 right-0 h-96 w-96 rounded-full bg-cyan-300/20 blur-3xl dark:bg-cyan-500/10" />

    <div class="relative mx-auto flex min-h-screen max-w-[88rem]">
      <!-- 桌面端品牌视觉 -->
      <aside class="relative m-4 hidden w-[46%] overflow-hidden rounded-[2rem] bg-[#081120] p-10 text-white lg:flex lg:flex-col lg:justify-between">
        <div class="absolute inset-0 bg-[radial-gradient(ellipse_at_20%_10%,rgba(37,99,235,0.45),transparent_52%),radial-gradient(ellipse_at_85%_75%,rgba(6,182,212,0.28),transparent_50%)]" />
        <div class="absolute inset-0 opacity-[0.13] [background-image:linear-gradient(rgba(255,255,255,.5)_1px,transparent_1px),linear-gradient(90deg,rgba(255,255,255,.5)_1px,transparent_1px)] [background-size:44px_44px]" />
        <div class="absolute -right-32 top-1/2 h-[30rem] w-[30rem] -translate-y-1/2 rounded-full border border-white/10" />
        <div class="absolute -right-20 top-1/2 h-[22rem] w-[22rem] -translate-y-1/2 rounded-full border border-white/10" />
        <div class="absolute -right-8 top-1/2 h-[14rem] w-[14rem] -translate-y-1/2 rounded-full border border-cyan-300/20" />

        <div class="relative">
          <BrandLogo :size="34" class="text-white" />
        </div>

        <div class="relative max-w-md">
          <p class="text-xs font-medium uppercase tracking-[0.24em] text-cyan-300/90">Zero-client tunnel</p>
          <h1 class="mt-4 text-[2.65rem] font-semibold leading-[1.12] tracking-[-0.04em]">
            把内网服务，<br />接到一条安全的隧道。
          </h1>
          <p class="mt-4 max-w-sm text-sm leading-6 text-white/55">
            无需安装客户端，用系统自带的 SSH 即可把 HTTP、TCP 与远程桌面安全地带到公网。
          </p>
          <ul class="mt-8 space-y-3 text-sm text-white/70">
            <li class="flex items-center gap-3"><span class="h-1.5 w-1.5 rounded-full bg-cyan-300" />零客户端 SSH 隧道</li>
            <li class="flex items-center gap-3"><span class="h-1.5 w-1.5 rounded-full bg-cyan-300" />HTTP / TCP / 远程桌面</li>
            <li class="flex items-center gap-3"><span class="h-1.5 w-1.5 rounded-full bg-cyan-300" />细粒度权限、审计与流量</li>
          </ul>
        </div>

        <p class="relative text-xs text-white/35">PureTun · 纯洞 · 自托管内网穿透</p>
      </aside>

      <!-- 表单区 -->
      <main class="flex min-h-screen flex-1 flex-col px-5 py-6 sm:px-10 lg:px-16 lg:py-10">
        <div class="flex min-h-10 items-center justify-between">
          <div class="lg:hidden"><BrandLogo :size="28" /></div>
          <button
            type="button"
            class="ml-auto rounded-full border border-neutral-200 bg-white/70 p-2.5 text-neutral-500 shadow-sm transition-colors hover:text-neutral-900 dark:border-neutral-800 dark:bg-neutral-900/60 dark:text-neutral-400 dark:hover:text-neutral-100"
            :aria-label="theme === 'dark' ? '切换到浅色主题' : '切换到深色主题'"
            @click="switchTheme"
          >
            <Sun v-if="theme === 'dark'" class="h-4 w-4" />
            <Moon v-else class="h-4 w-4" />
          </button>
        </div>

        <div class="flex flex-1 items-center justify-center py-8">
          <div class="w-full max-w-[24rem]">
            <slot />
          </div>
        </div>

        <p class="text-center text-[11px] text-neutral-400 dark:text-neutral-600">
          PureTun · 零客户端内网穿透
        </p>
      </main>
    </div>
  </div>
</template>
