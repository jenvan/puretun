<script setup lang="ts">
import { Download, Info, Smartphone } from "lucide-vue-next"
import { usePwaInstall } from "@/lib/pwa"

const { canInstall, installed, secure, isIOS, install } = usePwaInstall()
</script>

<template>
  <div class="rounded-xl border border-neutral-200 bg-white p-4 dark:border-neutral-800 dark:bg-neutral-900">
    <div class="flex items-start gap-3">
      <img src="/icons/bolt-192.png" alt="" class="h-11 w-11 shrink-0 rounded-xl shadow-sm" />
      <div class="min-w-0 flex-1">
        <h2 class="text-base font-semibold">安装应用</h2>
        <p class="mt-1 text-sm text-neutral-500">把 PureTun 添加到桌面，以独立窗口打开，减少浏览器地址栏干扰。</p>

        <p v-if="installed" class="mt-3 rounded-md bg-emerald-50 px-3 py-2 text-xs text-emerald-700 dark:bg-emerald-950 dark:text-emerald-300">
          当前已作为独立应用运行。
        </p>
        <p v-else-if="!secure" class="mt-3 flex gap-2 rounded-md bg-amber-50 px-3 py-2 text-xs leading-5 text-amber-800 dark:bg-amber-950 dark:text-amber-200">
          <Info class="mt-0.5 h-3.5 w-3.5 shrink-0" />
          当前不是安全上下文。浏览器只在 HTTPS（或 localhost）下注册 Service Worker 并提供安装入口，请先用有效证书通过 HTTPS 访问。
        </p>
        <div v-else-if="canInstall" class="mt-3">
          <button
            type="button"
            class="inline-flex h-9 items-center gap-2 rounded-lg bg-blue-600 px-3 text-sm font-medium text-white hover:bg-blue-500"
            @click="install"
          >
            <Download class="h-4 w-4" /> 安装到桌面
          </button>
        </div>
        <p v-else-if="isIOS" class="mt-3 flex gap-2 rounded-md bg-neutral-100 px-3 py-2 text-xs leading-5 text-neutral-600 dark:bg-neutral-800 dark:text-neutral-300">
          <Smartphone class="mt-0.5 h-3.5 w-3.5 shrink-0" />
          iPhone / iPad：用 Safari 打开，点击分享按钮，选择“添加到主屏幕”。
        </p>
        <p v-else class="mt-3 rounded-md bg-neutral-100 px-3 py-2 text-xs leading-5 text-neutral-500 dark:bg-neutral-800 dark:text-neutral-400">
          浏览器暂未提供安装入口。请使用 Chrome / Edge，并通过 HTTPS 访问；也可以打开浏览器菜单选择“安装应用”。首次安装入口通常需要页面加载完成后才出现。
        </p>
      </div>
    </div>
  </div>
</template>
