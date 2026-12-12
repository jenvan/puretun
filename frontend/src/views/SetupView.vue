<script setup lang="ts">
import { ref } from "vue"
import { useRouter } from "vue-router"
import { api, ApiError } from "@/lib/api"
import { refreshMe } from "@/lib/session"
import Button from "@/components/ui/Button.vue"
import Input from "@/components/ui/Input.vue"
import Label from "@/components/ui/Label.vue"
import Card from "@/components/ui/Card.vue"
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
    await router.push({ name: "dashboard" })
  } catch (err) {
    error.value = err instanceof ApiError ? err.message : "初始化失败"
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="mx-auto max-w-md space-y-4">
    <h1 class="text-2xl font-semibold">初始化 PureTun</h1>
    <p class="text-sm text-neutral-500">
      首次启动时控制台会输出一次性初始化令牌；也可在服务器本机运行 <code class="rounded bg-neutral-100 px-1 dark:bg-neutral-800">puretun setup-token</code> 重新签发。
    </p>
    <Card>
      <form class="space-y-4" @submit.prevent="submit">
        <Alert v-if="error" tone="error">{{ error }}</Alert>
        <div class="space-y-1.5">
          <Label>初始化令牌</Label>
          <Input v-model="token" placeholder="一次性令牌" autocomplete="off" required />
        </div>
        <div class="space-y-1.5">
          <Label>管理员用户名</Label>
          <Input v-model="username" autocomplete="username" required />
        </div>
        <div class="space-y-1.5">
          <Label>密码（12–1024 字节）</Label>
          <Input v-model="password" type="password" autocomplete="new-password" required />
        </div>
        <div class="space-y-1.5">
          <Label>确认密码</Label>
          <Input v-model="confirm" type="password" autocomplete="new-password" required />
        </div>
        <Button type="submit" :disabled="busy" class="w-full">{{ busy ? "创建中…" : "创建管理员" }}</Button>
      </form>
    </Card>
  </div>
</template>
