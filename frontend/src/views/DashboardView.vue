<script setup lang="ts">
import { computed } from "vue"
import { state } from "@/lib/session"
import Card from "@/components/ui/Card.vue"
import Badge from "@/components/ui/Badge.vue"

const me = computed(() => state.me)
const expires = computed(() => {
  const value = me.value?.expires_at
  return value ? new Date(value).toLocaleString() : "不限"
})
</script>

<template>
  <div v-if="me" class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h1 class="text-2xl font-semibold">你好，{{ me.username }}</h1>
        <p class="mt-1 text-sm text-neutral-500">管理映射、连接与安全设置。</p>
      </div>
      <Badge :tone="me.role === 'admin' ? 'success' : 'neutral'">{{ me.role === "admin" ? "管理员" : "用户" }}</Badge>
    </div>

    <div class="grid gap-4 md:grid-cols-3">
      <Card>
        <p class="text-sm text-neutral-500">并发连接配额</p>
        <p class="mt-2 text-3xl font-semibold">{{ me.quotas.max_connections }}</p>
        <p class="mt-1 text-xs text-neutral-500">同一账号同时保持的 SSH 连接数</p>
      </Card>
      <Card>
        <p class="text-sm text-neutral-500">映射配额</p>
        <p class="mt-2 text-3xl font-semibold">{{ me.quotas.max_mappings }}</p>
        <p class="mt-1 text-xs text-neutral-500">持久映射数量上限</p>
      </Card>
      <Card>
        <p class="text-sm text-neutral-500">原生公网 TCP</p>
        <p class="mt-2 text-3xl font-semibold">{{ me.quotas.allow_tcp ? "已授权" : "未授权" }}</p>
        <p class="mt-1 text-xs text-neutral-500">允许端口：{{ me.allowed_ports.length ? me.allowed_ports.join(", ") : "未单独授权" }}</p>
      </Card>
    </div>

    <div class="grid gap-4 md:grid-cols-2">
      <Card>
        <h2 class="text-base font-semibold">账号状态</h2>
        <dl class="mt-3 space-y-2 text-sm">
          <div class="flex justify-between"><dt class="text-neutral-500">有效期至</dt><dd>{{ expires }}</dd></div>
          <div class="flex justify-between"><dt class="text-neutral-500">两步验证</dt><dd>{{ me.totp_enabled ? "已启用" : "未启用" }}</dd></div>
          <div class="flex justify-between"><dt class="text-neutral-500">恢复码剩余</dt><dd>{{ me.recovery_codes }}</dd></div>
          <div class="flex justify-between"><dt class="text-neutral-500">登录设备</dt><dd>{{ me.active_sessions }}</dd></div>
        </dl>
        <RouterLink to="/settings" class="mt-4 inline-block text-sm font-medium underline underline-offset-4">前往个人中心</RouterLink>
      </Card>
      <Card>
        <h2 class="text-base font-semibold">映射</h2>
        <p class="mt-3 text-sm text-neutral-500">
          在映射页创建 HTTP/TCP/SSH/VNC/RDP 映射，复制命令到客户端建立反向隧道，并控制私有或匿名访问。
        </p>
        <RouterLink to="/mappings" class="mt-4 inline-block text-sm font-medium underline underline-offset-4">前往映射页</RouterLink>
      </Card>
    </div>
  </div>
</template>
