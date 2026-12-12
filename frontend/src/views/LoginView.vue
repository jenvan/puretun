<script setup lang="ts">
import { ref } from "vue"
import { useRoute, useRouter } from "vue-router"
import { ApiError } from "@/lib/api"
import { completeTOTP, login, refreshMe } from "@/lib/session"
import Button from "@/components/ui/Button.vue"
import Input from "@/components/ui/Input.vue"
import Label from "@/components/ui/Label.vue"
import Card from "@/components/ui/Card.vue"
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
</script>

<template>
  <div class="mx-auto max-w-md space-y-4">
    <h1 class="text-2xl font-semibold">登录 PureTun</h1>
    <Card>
      <form v-if="step === 'credentials'" class="space-y-4" @submit.prevent="submitCredentials">
        <Alert v-if="error" tone="error">{{ error }}</Alert>
        <div class="space-y-1.5">
          <Label>用户名</Label>
          <Input v-model="username" autocomplete="username" required />
        </div>
        <div class="space-y-1.5">
          <Label>密码</Label>
          <Input v-model="password" type="password" autocomplete="current-password" required />
        </div>
        <Button type="submit" :disabled="busy" class="w-full">{{ busy ? "登录中…" : "登录" }}</Button>
      </form>
      <form v-else class="space-y-4" @submit.prevent="submitCode">
        <Alert v-if="error" tone="error">{{ error }}</Alert>
        <p class="text-sm text-neutral-500">请输入验证器 6 位动态码，或使用一次性恢复码。</p>
        <div class="space-y-1.5">
          <Label>动态码 / 恢复码</Label>
          <Input v-model="code" autocomplete="one-time-code" placeholder="123456 或 xxxxx-xxxxx-xxxxxx" required />
        </div>
        <Button type="submit" :disabled="busy" class="w-full">{{ busy ? "验证中…" : "完成登录" }}</Button>
      </form>
    </Card>
  </div>
</template>
