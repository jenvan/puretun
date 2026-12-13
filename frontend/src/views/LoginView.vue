<script setup lang="ts">
import { ref } from "vue"
import { useRoute, useRouter } from "vue-router"
import { ArrowLeft, ArrowRight, ShieldCheck } from "lucide-vue-next"
import { ApiError } from "@/lib/api"
import { completeTOTP, login, refreshMe } from "@/lib/session"
import AuthLayout from "@/components/AuthLayout.vue"
import Input from "@/components/ui/Input.vue"
import Label from "@/components/ui/Label.vue"
import Alert from "@/components/ui/Alert.vue"

const route = useRoute()
const router = useRouter()
const step = ref<"credentials" | "totp">(route.query.step === "totp" ? "totp" : "credentials")
const username = ref("")
const password = ref("")
const code = ref("")
const error = ref("")
const busy = ref(false)

function redirectTarget(): string {
  const target = route.query.redirect
  return typeof target === "string" && target.startsWith("/") && !target.startsWith("//") ? target : "/"
}

async function submitCredentials() {
  error.value = ""
  busy.value = true
  try {
    const totpRequired = await login(username.value.trim(), password.value)
    if (totpRequired) {
      step.value = "totp"
    } else {
      await refreshMe()
      await router.push(redirectTarget())
    }
  } catch (err) {
    error.value = err instanceof ApiError ? err.message : "登录失败"
  } finally {
    busy.value = false
  }
}

async function submitCode() {
  error.value = ""
  busy.value = true
  try {
    await completeTOTP(code.value.trim())
    await router.push(redirectTarget())
  } catch (err) {
    error.value = err instanceof ApiError ? err.message : "验证失败"
  } finally {
    busy.value = false
  }
}

function backToCredentials() {
  step.value = "credentials"
  code.value = ""
  error.value = ""
}
</script>

<template>
  <AuthLayout>
    <div class="rounded-2xl border border-neutral-200/80 bg-white/90 p-6 shadow-[0_24px_70px_-40px_rgba(15,23,42,0.45)] backdrop-blur dark:border-neutral-800 dark:bg-neutral-900/85 sm:p-7">
      <div>
        <p class="text-[11px] font-medium uppercase tracking-[0.2em] text-blue-600 dark:text-blue-400">
          {{ step === "credentials" ? "Welcome back" : "Two-factor" }}
        </p>
        <h1 class="mt-2 text-[1.65rem] font-semibold tracking-[-0.035em]">
          {{ step === "credentials" ? "登录 PureTun" : "两步验证" }}
        </h1>
        <p class="mt-1.5 text-sm leading-6 text-neutral-500">
          {{ step === "credentials" ? "使用你的账号继续管理隧道与远程会话。" : `请输入 ${username || "账号"} 的验证器动态码或一次性恢复码。` }}
        </p>
      </div>

      <Alert v-if="error" tone="error" class="mt-5">{{ error }}</Alert>

      <form v-if="step === 'credentials'" class="mt-6 space-y-4" @submit.prevent="submitCredentials">
        <div class="space-y-1.5">
          <Label>账号</Label>
          <Input v-model="username" autocomplete="username" placeholder="用户名" required />
        </div>
        <div class="space-y-1.5">
          <Label>密码</Label>
          <Input v-model="password" type="password" autocomplete="current-password" placeholder="输入密码" required />
        </div>
        <button
          type="submit"
          :disabled="busy"
          class="mt-1 inline-flex h-10 w-full items-center justify-center gap-2 rounded-lg bg-blue-600 text-sm font-medium text-white shadow-lg shadow-blue-600/20 transition-colors hover:bg-blue-500 disabled:pointer-events-none disabled:opacity-60"
        >
          {{ busy ? "登录中…" : "登录" }}
          <ArrowRight v-if="!busy" class="h-4 w-4" />
        </button>
      </form>

      <form v-else class="mt-6 space-y-4" @submit.prevent="submitCode">
        <div class="space-y-1.5">
          <Label>动态码 / 恢复码</Label>
          <Input v-model="code" autocomplete="one-time-code" placeholder="123456 或 xxxxx-xxxxx-xxxxxx" required />
        </div>
        <button
          type="submit"
          :disabled="busy"
          class="inline-flex h-10 w-full items-center justify-center gap-2 rounded-lg bg-blue-600 text-sm font-medium text-white shadow-lg shadow-blue-600/20 transition-colors hover:bg-blue-500 disabled:pointer-events-none disabled:opacity-60"
        >
          {{ busy ? "验证中…" : "完成登录" }}
          <ShieldCheck v-if="!busy" class="h-4 w-4" />
        </button>
        <button type="button" class="flex w-full items-center justify-center gap-1 text-xs text-neutral-500 hover:text-neutral-900 dark:hover:text-neutral-100" @click="backToCredentials">
          <ArrowLeft class="h-3.5 w-3.5" /> 返回账号密码
        </button>
      </form>

      <div class="mt-6 border-t border-neutral-100 pt-4 dark:border-neutral-800">
        <p class="text-center text-[11px] leading-5 text-neutral-400 dark:text-neutral-500">
          账号由实例管理员创建。连续失败会触发登录频控。
        </p>
      </div>
    </div>
  </AuthLayout>
</template>
