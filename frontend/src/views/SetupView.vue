<script setup lang="ts">
import { ref } from "vue"
import { useRouter } from "vue-router"
import { ArrowRight } from "lucide-vue-next"
import { api, ApiError } from "@/lib/api"
import { refreshMe } from "@/lib/session"
import AuthLayout from "@/components/AuthLayout.vue"
import Input from "@/components/ui/Input.vue"
import Label from "@/components/ui/Label.vue"
import Alert from "@/components/ui/Alert.vue"

const router = useRouter()
const token = ref("")
const username = ref("admin")
const password = ref("")
const confirm = ref("")
const error = ref("")
const busy = ref(false)

async function submit() {
  error.value = ""
  if (password.value !== confirm.value) {
    error.value = "两次输入的密码不一致"
    return
  }
  busy.value = true
  try {
    await api.post("/api/setup", { token: token.value.trim(), username: username.value.trim(), password: password.value })
    await refreshMe()
    await router.push({ name: "home" })
  } catch (err) {
    error.value = err instanceof ApiError ? err.message : "初始化失败"
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <AuthLayout>
    <div class="rounded-2xl border border-neutral-200/80 bg-white/90 p-6 shadow-[0_24px_70px_-40px_rgba(15,23,42,0.45)] backdrop-blur dark:border-neutral-800 dark:bg-neutral-900/85 sm:p-7">
      <p class="text-[11px] font-medium uppercase tracking-[0.2em] text-blue-600 dark:text-blue-400">First run</p>
      <h1 class="mt-2 text-[1.65rem] font-semibold tracking-[-0.035em]">初始化实例</h1>
      <p class="mt-1.5 text-sm leading-6 text-neutral-500">
        创建第一个管理员。令牌由服务器控制台输出，也可在本机运行
        <code class="rounded bg-neutral-100 px-1 py-0.5 text-[11px] dark:bg-neutral-800">puretun setup-token</code>
        重新签发。
      </p>

      <Alert v-if="error" tone="error" class="mt-5">{{ error }}</Alert>

      <form class="mt-6 space-y-4" @submit.prevent="submit">
        <div class="space-y-1.5">
          <Label>初始化令牌</Label>
          <Input v-model="token" placeholder="一次性令牌" autocomplete="off" required />
        </div>
        <div class="space-y-1.5">
          <Label>管理员用户名</Label>
          <Input v-model="username" autocomplete="username" required />
        </div>
        <div class="grid gap-4 sm:grid-cols-2">
          <div class="space-y-1.5">
            <Label>密码</Label>
            <Input v-model="password" type="password" autocomplete="new-password" placeholder="12–1024 字节" required />
          </div>
          <div class="space-y-1.5">
            <Label>确认密码</Label>
            <Input v-model="confirm" type="password" autocomplete="new-password" placeholder="再次输入" required />
          </div>
        </div>
        <button
          type="submit"
          :disabled="busy"
          class="mt-1 inline-flex h-10 w-full items-center justify-center gap-2 rounded-lg bg-blue-600 text-sm font-medium text-white shadow-lg shadow-blue-600/20 transition-colors hover:bg-blue-500 disabled:pointer-events-none disabled:opacity-60"
        >
          {{ busy ? "创建中…" : "创建管理员" }}
          <ArrowRight v-if="!busy" class="h-4 w-4" />
        </button>
      </form>
    </div>
  </AuthLayout>
</template>
