<script setup lang="ts">
import { computed, onMounted, ref } from "vue"
import { api, ApiError, type Me, type SSHKey, type WebSession } from "@/lib/api"
import { refreshMe, state } from "@/lib/session"
import Button from "@/components/ui/Button.vue"
import Input from "@/components/ui/Input.vue"
import Label from "@/components/ui/Label.vue"
import Card from "@/components/ui/Card.vue"
import Alert from "@/components/ui/Alert.vue"
import Badge from "@/components/ui/Badge.vue"

const me = computed<Me | null>(() => state.me)
const error = ref("")
const notice = ref("")

function report(err: unknown, fallback = "操作失败") {
  if (err instanceof ApiError) {
    error.value = err.message
    if (err.code === "reauth_required") notice.value = "该操作需要重新验证，请在上方完成再认证。"
  } else {
    error.value = fallback
  }
}
function clearMessages() {
  error.value = ""
  notice.value = ""
}

// 再认证
const reauthPassword = ref("")
const reauthCode = ref("")
const reauthBusy = ref(false)
async function doReauth() {
  clearMessages()
  reauthBusy.value = true
  try {
    await api.post("/api/auth/reauth", { password: reauthPassword.value, code: reauthCode.value })
    reauthPassword.value = ""
    reauthCode.value = ""
    await refreshMe()
    notice.value = "重新验证成功，可执行敏感操作。"
  } catch (err) {
    report(err, "再认证失败")
  } finally {
    reauthBusy.value = false
  }
}

// 改密
const currentPassword = ref("")
const newPassword = ref("")
const passwordBusy = ref(false)
async function changePassword() {
  clearMessages()
  passwordBusy.value = true
  try {
    await api.post("/api/me/password", { current_password: currentPassword.value, new_password: newPassword.value })
    currentPassword.value = ""
    newPassword.value = ""
    notice.value = "密码已更新，其他设备的登录会话已撤销。"
  } catch (err) {
    report(err, "修改密码失败")
  } finally {
    passwordBusy.value = false
  }
}

// 公钥
const keys = ref<SSHKey[]>([])
const keyName = ref("")
const keyValue = ref("")
const keyBusy = ref(false)
async function loadKeys() {
  try {
    const resp = await api.get<{ keys: SSHKey[] }>("/api/me/keys")
    keys.value = resp.keys ?? []
  } catch (err) {
    report(err, "读取公钥失败")
  }
}
async function addKey() {
  clearMessages()
  keyBusy.value = true
  try {
    await api.post("/api/me/keys", { name: keyName.value.trim(), public_key: keyValue.value.trim() })
    keyName.value = ""
    keyValue.value = ""
    await loadKeys()
    notice.value = "公钥已登记，可用于 SSH 公钥登录。"
  } catch (err) {
    report(err, "登记公钥失败")
  } finally {
    keyBusy.value = false
  }
}
async function removeKey(name: string) {
  clearMessages()
  try {
    await api.del(`/api/me/keys/${encodeURIComponent(name)}`)
    await loadKeys()
  } catch (err) {
    report(err, "删除公钥失败")
  }
}

// 两步验证
const totpSecret = ref("")
const totpURL = ref("")
const totpCode = ref("")
const recoveryCodes = ref<string[]>([])
const totpBusy = ref(false)
async function setupTOTP() {
  clearMessages()
  totpBusy.value = true
  try {
    const resp = await api.post<{ secret: string; otpauth_url: string }>("/api/me/totp/setup")
    totpSecret.value = resp.secret
    totpURL.value = resp.otpauth_url
  } catch (err) {
    report(err, "无法开始绑定两步验证")
  } finally {
    totpBusy.value = false
  }
}
async function enableTOTP() {
  clearMessages()
  totpBusy.value = true
  try {
    const resp = await api.post<{ recovery_codes: string[] }>("/api/me/totp/enable", { code: totpCode.value.trim() })
    recoveryCodes.value = resp.recovery_codes
    totpSecret.value = ""
    totpURL.value = ""
    totpCode.value = ""
    await refreshMe()
    notice.value = "两步验证已启用，请立即保存恢复码。"
  } catch (err) {
    report(err, "启用两步验证失败")
  } finally {
    totpBusy.value = false
  }
}
async function disableTOTP() {
  clearMessages()
  totpBusy.value = true
  try {
    await api.post("/api/me/totp/disable", { code: totpCode.value.trim() })
    totpCode.value = ""
    await refreshMe()
    notice.value = "两步验证已关闭。"
  } catch (err) {
    report(err, "关闭两步验证失败")
  } finally {
    totpBusy.value = false
  }
}
async function regenerateCodes() {
  clearMessages()
  totpBusy.value = true
  try {
    const resp = await api.post<{ recovery_codes: string[] }>("/api/me/recovery-codes", { code: totpCode.value.trim() })
    recoveryCodes.value = resp.recovery_codes
    await refreshMe()
    notice.value = "恢复码已重新生成，旧的恢复码全部失效。"
  } catch (err) {
    report(err, "重新生成恢复码失败")
  } finally {
    totpBusy.value = false
  }
}

// 设备会话
const sessions = ref<WebSession[]>([])
async function loadSessions() {
  try {
    const resp = await api.get<{ sessions: WebSession[] }>("/api/me/sessions")
    sessions.value = resp.sessions ?? []
  } catch (err) {
    report(err, "读取登录设备失败")
  }
}
async function revokeSession(id: string) {
  clearMessages()
  try {
    await api.del(`/api/me/sessions/${encodeURIComponent(id)}`)
    await loadSessions()
  } catch (err) {
    report(err, "撤销会话失败")
  }
}
async function revokeOthers() {
  clearMessages()
  try {
    await api.post("/api/me/sessions/revoke-others")
    await loadSessions()
    notice.value = "其他设备已退出登录。"
  } catch (err) {
    report(err, "撤销其他会话失败")
  }
}

onMounted(async () => {
  await Promise.all([loadKeys(), loadSessions()])
})
</script>

<template>
  <div v-if="me" class="space-y-6">
    <div class="flex flex-wrap items-center justify-between gap-3">
      <h1 class="text-2xl font-semibold">个人中心</h1>
      <Badge :tone="me.reauth_fresh ? 'success' : 'warning'">{{ me.reauth_fresh ? "近期已再认证" : "敏感操作需再认证" }}</Badge>
    </div>
    <Alert v-if="error" tone="error">{{ error }}</Alert>
    <Alert v-if="notice" tone="success">{{ notice }}</Alert>

    <Card>
      <h2 class="text-base font-semibold">重新验证</h2>
      <p class="mt-1 text-sm text-neutral-500">改密、公钥与两步验证等敏感操作需要在 5 分钟内重新输入密码{{ me.totp_enabled ? "与动态码" : "" }}。</p>
      <form class="mt-4 grid gap-3 md:grid-cols-3" @submit.prevent="doReauth">
        <div class="space-y-1.5">
          <Label>当前密码</Label>
          <Input v-model="reauthPassword" type="password" autocomplete="current-password" required />
        </div>
        <div v-if="me.totp_enabled" class="space-y-1.5">
          <Label>动态码 / 恢复码</Label>
          <Input v-model="reauthCode" autocomplete="one-time-code" placeholder="可选填恢复码" />
        </div>
        <div class="flex items-end">
          <Button type="submit" :disabled="reauthBusy">{{ reauthBusy ? "验证中…" : "重新验证" }}</Button>
        </div>
      </form>
    </Card>

    <div class="grid gap-6 lg:grid-cols-2">
      <Card>
        <h2 class="text-base font-semibold">修改密码</h2>
        <form class="mt-4 space-y-3" @submit.prevent="changePassword">
          <div class="space-y-1.5">
            <Label>当前密码</Label>
            <Input v-model="currentPassword" type="password" autocomplete="current-password" required />
          </div>
          <div class="space-y-1.5">
            <Label>新密码（12–1024 字节）</Label>
            <Input v-model="newPassword" type="password" autocomplete="new-password" required />
          </div>
          <Button type="submit" :disabled="passwordBusy">更新密码</Button>
        </form>
      </Card>

      <Card>
        <h2 class="text-base font-semibold">SSH 公钥</h2>
        <p class="mt-1 text-sm text-neutral-500">用于 <code>ssh -i</code> 接入；每把钥匙需唯一名称。</p>
        <form class="mt-3 space-y-3" @submit.prevent="addKey">
          <div class="space-y-1.5">
            <Label>名称</Label>
            <Input v-model="keyName" placeholder="laptop" required />
          </div>
          <div class="space-y-1.5">
            <Label>公钥（authorized_keys 行）</Label>
            <textarea
              v-model="keyValue"
              rows="3"
              required
              class="w-full rounded-md border border-neutral-300 bg-white p-2 font-mono text-xs outline-none focus:border-neutral-500 dark:border-neutral-700 dark:bg-neutral-900"
              placeholder="ssh-ed25519 AAAA... user@host"
            />
          </div>
          <Button type="submit" :disabled="keyBusy">登记公钥</Button>
        </form>
        <ul class="mt-4 divide-y divide-neutral-200 text-sm dark:divide-neutral-800">
          <li v-for="key in keys" :key="key.id" class="flex items-center justify-between gap-3 py-2">
            <div class="min-w-0">
              <p class="font-medium">{{ key.name }} <span class="text-xs text-neutral-500">{{ key.algorithm }}</span></p>
              <p class="truncate font-mono text-xs text-neutral-500">{{ key.fingerprint }}</p>
            </div>
            <Button variant="ghost" size="sm" @click="removeKey(key.name)">删除</Button>
          </li>
          <li v-if="!keys.length" class="py-2 text-neutral-500">尚未登记公钥。</li>
        </ul>
      </Card>

      <Card>
        <h2 class="text-base font-semibold">两步验证</h2>
        <p class="mt-1 text-sm text-neutral-500">
          {{ me.totp_enabled ? `已启用，剩余恢复码 ${me.recovery_codes} 个。` : "未启用。绑定后登录需要动态码。" }}
        </p>
        <div v-if="totpSecret" class="mt-3 space-y-3">
          <p class="text-sm">在验证器中添加账户，密钥：<code class="rounded bg-neutral-100 px-1 font-mono text-xs dark:bg-neutral-800">{{ totpSecret }}</code></p>
          <p class="break-all text-xs text-neutral-500">{{ totpURL }}</p>
        </div>
        <div class="mt-4 space-y-3">
          <div class="space-y-1.5">
            <Label>动态码 / 恢复码</Label>
            <Input v-model="totpCode" autocomplete="one-time-code" placeholder="123456" />
          </div>
          <div class="flex flex-wrap gap-2">
            <Button v-if="!me.totp_enabled && !totpSecret" :disabled="totpBusy" variant="outline" @click="setupTOTP">开始绑定</Button>
            <Button v-if="!me.totp_enabled && totpSecret" :disabled="totpBusy" @click="enableTOTP">启用</Button>
            <Button v-if="me.totp_enabled" :disabled="totpBusy" variant="outline" @click="regenerateCodes">重新生成恢复码</Button>
            <Button v-if="me.totp_enabled" :disabled="totpBusy" variant="destructive" @click="disableTOTP">关闭两步验证</Button>
          </div>
          <div v-if="recoveryCodes.length" class="rounded-md border border-amber-200 bg-amber-50 p-3 text-sm dark:border-amber-900 dark:bg-amber-950">
            <p class="font-medium">请立即保存以下恢复码（仅显示一次）：</p>
            <ul class="mt-2 grid grid-cols-2 gap-1 font-mono text-xs">
              <li v-for="code in recoveryCodes" :key="code">{{ code }}</li>
            </ul>
          </div>
        </div>
      </Card>

      <Card>
        <div class="flex items-center justify-between">
          <h2 class="text-base font-semibold">登录设备</h2>
          <Button variant="outline" size="sm" @click="revokeOthers">撤销其他设备</Button>
        </div>
        <ul class="mt-3 divide-y divide-neutral-200 text-sm dark:divide-neutral-800">
          <li v-for="sess in sessions" :key="sess.id" class="flex items-start justify-between gap-3 py-2">
            <div class="min-w-0">
              <p class="truncate font-medium">
                {{ sess.user_agent || "未知客户端" }}
                <Badge v-if="sess.current" tone="success" class="ml-1">当前</Badge>
              </p>
              <p class="text-xs text-neutral-500">{{ sess.ip || "未知来源" }} · 最近活动 {{ new Date(sess.last_seen_at).toLocaleString() }}</p>
            </div>
            <Button variant="ghost" size="sm" :disabled="sess.current" @click="revokeSession(sess.id)">撤销</Button>
          </li>
        </ul>
      </Card>
    </div>
  </div>
</template>
