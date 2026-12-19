<script setup lang="ts">
import { computed, onMounted, ref } from "vue"
import qrcode from "qrcode-generator"
import { api, ApiError, type Me, type SSHKey, type WebSession } from "@/lib/api"
import { refreshMe, state } from "@/lib/session"
import Button from "@/components/ui/Button.vue"
import Input from "@/components/ui/Input.vue"
import Label from "@/components/ui/Label.vue"
import Card from "@/components/ui/Card.vue"
import Alert from "@/components/ui/Alert.vue"
import Badge from "@/components/ui/Badge.vue"
import PwaInstallCard from "@/components/PwaInstallCard.vue"

const me = computed<Me | null>(() => state.me)
type SettingsTab = "security" | "keys" | "devices" | "account"
const tab = ref<SettingsTab>("security")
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
const newPassword = ref("")
const passwordBusy = ref(false)
async function changePassword() {
  clearMessages()
  passwordBusy.value = true
  try {
    await api.post("/api/me/password", { new_password: newPassword.value })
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
const totpQR = computed(() => {
  if (!totpURL.value) return ""
  const qr = qrcode(0, "M")
  qr.addData(totpURL.value)
  qr.make()
  return qr.createDataURL(8, 0)
})
const totpCode = ref("")
const recoveryCodes = ref<string[]>([])
const totpBusy = ref(false)
async function setupTOTP() {
  clearMessages()
  totpBusy.value = true
  try {
    totpCode.value = ""
    recoveryCodes.value = []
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
    notice.value = "两步验证已启用，当前登录有效期已延长，请立即保存恢复码。"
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
    totpSecret.value = ""
    totpURL.value = ""
    recoveryCodes.value = []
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
  <div v-if="me" class="space-y-3 sm:space-y-5">
    <div class="h-12 sm:hidden" />
    <div data-mobile-bar="settings" class="fixed inset-x-0 top-14 z-20 border-b border-neutral-200 bg-neutral-50/95 px-4 py-2 text-sm backdrop-blur dark:border-neutral-800 dark:bg-neutral-950/95 sm:static sm:mx-0 sm:border-0 sm:bg-transparent sm:p-0 sm:backdrop-blur-none">
      <div class="mx-auto flex max-w-6xl gap-1 overflow-x-auto">
      <button
        v-for="item in [
          { id: 'security', label: '账户安全' },
          { id: 'keys', label: 'SSH 公钥' },
          { id: 'devices', label: '登录设备' },
          { id: 'account', label: '配额与账户' },
        ]"
        :key="item.id"
        type="button"
        class="shrink-0 rounded-md px-3 py-1.5"
        :class="tab === item.id ? 'bg-blue-600 text-white shadow-sm shadow-blue-600/20 dark:bg-blue-500' : 'text-neutral-600 hover:bg-neutral-100 dark:text-neutral-400 dark:hover:bg-neutral-800'"
        @click="tab = item.id as SettingsTab"
      >
        {{ item.label }}
      </button>
      </div>
    </div>

    <Alert v-if="error" tone="error">{{ error }}</Alert>
    <Alert v-if="notice" tone="success">{{ notice }}</Alert>

    <template v-if="tab === 'security'">
      <Card>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <h2 class="text-base font-semibold">重新验证</h2>
          <Badge :tone="me.reauth_fresh ? 'success' : 'warning'">{{ me.reauth_fresh ? "近期已再认证" : "敏感操作需再认证" }}</Badge>
        </div>
        <p class="mt-1 text-sm text-neutral-500">改密、公钥与两步验证等敏感操作需要在 5 分钟内重新输入密码{{ me.totp_enabled ? "与动态码" : "" }}。</p>
        <form class="mt-4 grid gap-3 md:grid-cols-3" @submit.prevent="doReauth">
          <div class="space-y-1.5"><Label>当前密码</Label><Input v-model="reauthPassword" type="password" autocomplete="current-password" required /></div>
          <div v-if="me.totp_enabled" class="space-y-1.5"><Label>动态码 / 恢复码</Label><Input v-model="reauthCode" autocomplete="one-time-code" placeholder="可选填恢复码" /></div>
          <div class="flex items-end"><Button type="submit" :disabled="reauthBusy">{{ reauthBusy ? "验证中…" : "重新验证" }}</Button></div>
        </form>
      </Card>

      <div class="grid gap-4 lg:grid-cols-2">
        <Card>
          <h2 class="text-base font-semibold">修改密码</h2>
          <p class="mt-1 text-sm text-neutral-500">需先在上方完成重新验证；修改后其他设备会话会自动撤销。</p>
          <form class="mt-4 space-y-3" @submit.prevent="changePassword">
            <div class="space-y-1.5"><Label>新密码（12–1024 字节）</Label><Input v-model="newPassword" type="password" autocomplete="new-password" required /></div>
            <Button type="submit" :disabled="passwordBusy">更新密码</Button>
          </form>
        </Card>

        <Card>
          <h2 class="text-base font-semibold">两步验证</h2>
          <p class="mt-1 text-sm text-neutral-500">
            {{ me.totp_enabled ? `已启用，登录有效期已延长，剩余恢复码 ${me.recovery_codes} 个。` : totpSecret ? "使用验证器扫码，输入动态码完成绑定。" : "未启用。启用并绑定验证器后，登录需要动态码。" }}
          </p>
          <div v-if="totpSecret && !me.totp_enabled" class="mt-4 flex flex-col items-center gap-3 rounded-xl border border-neutral-200 p-4 dark:border-neutral-800">
            <img v-if="totpQR" :src="totpQR" alt="两步验证二维码" class="h-48 w-48 rounded-md bg-white p-2" />
            <p class="text-center text-xs text-neutral-500">使用验证器扫码，或手动输入密钥：</p>
            <code class="break-all rounded bg-neutral-100 px-2 py-1 text-center font-mono text-xs dark:bg-neutral-800">{{ totpSecret }}</code>
          </div>
          <div v-if="!me.totp_enabled && !totpSecret" class="mt-4">
            <Button :disabled="totpBusy" @click="setupTOTP">启用</Button>
          </div>
          <div v-if="!me.totp_enabled && totpSecret" class="mt-4 space-y-3">
            <div class="space-y-1.5"><Label>动态码</Label><Input v-model="totpCode" autocomplete="one-time-code" placeholder="6 位动态码" /></div>
            <Button :disabled="totpBusy" @click="enableTOTP">绑定</Button>
          </div>
          <div v-if="me.totp_enabled" class="mt-4 space-y-3">
            <div class="space-y-1.5"><Label>动态码 / 恢复码</Label><Input v-model="totpCode" autocomplete="one-time-code" placeholder="6 位动态码或恢复码" /></div>
            <div class="flex flex-wrap gap-2">
              <Button :disabled="totpBusy" variant="outline" @click="regenerateCodes">重新生成恢复码</Button>
              <Button :disabled="totpBusy" variant="destructive" @click="disableTOTP">关闭两步验证</Button>
            </div>
          </div>
          <div v-if="recoveryCodes.length" class="mt-4 rounded-md border border-amber-200 bg-amber-50 p-3 text-sm dark:border-amber-900 dark:bg-amber-950">
            <p class="font-medium">请立即保存以下恢复码（仅显示一次）：</p>
            <ul class="mt-2 grid grid-cols-2 gap-1 font-mono text-xs"><li v-for="code in recoveryCodes" :key="code">{{ code }}</li></ul>
          </div>
        </Card>
      </div>
    </template>

    <template v-else-if="tab === 'keys'">
      <Card>
        <h2 class="text-base font-semibold">SSH 公钥</h2>
        <p class="mt-1 text-sm text-neutral-500">用于 <code>ssh -i</code> 接入；每把钥匙需唯一名称。</p>
        <form class="mt-3 grid gap-3 md:grid-cols-2" @submit.prevent="addKey">
          <div class="space-y-1.5"><Label>名称</Label><Input v-model="keyName" placeholder="laptop" required /></div>
          <div class="space-y-1.5 md:col-span-2">
            <Label>公钥（authorized_keys 行）</Label>
            <textarea v-model="keyValue" rows="3" required class="w-full rounded-md border border-neutral-300 bg-white p-2 font-mono text-xs outline-none focus:border-neutral-500 dark:border-neutral-700 dark:bg-neutral-900" placeholder="ssh-ed25519 AAAA... user@host" />
          </div>
          <div><Button type="submit" :disabled="keyBusy">登记公钥</Button></div>
        </form>
        <ul class="mt-4 divide-y divide-neutral-200 text-sm dark:divide-neutral-800">
          <li v-for="key in keys" :key="key.id" class="flex items-center justify-between gap-3 py-2">
            <div class="min-w-0"><p class="font-medium">{{ key.name }} <span class="text-xs text-neutral-500">{{ key.algorithm }}</span></p><p class="truncate font-mono text-xs text-neutral-500">{{ key.fingerprint }}</p></div>
            <Button variant="ghost" size="sm" @click="removeKey(key.name)">删除</Button>
          </li>
          <li v-if="!keys.length" class="py-2 text-neutral-500">尚未登记公钥。</li>
        </ul>
      </Card>
    </template>

    <template v-else-if="tab === 'devices'">
      <Card>
        <div class="flex items-center justify-between">
          <h2 class="text-base font-semibold">登录设备</h2>
          <Button variant="outline" size="sm" @click="revokeOthers">撤销其他设备</Button>
        </div>
        <ul class="mt-3 divide-y divide-neutral-200 text-sm dark:divide-neutral-800">
          <li v-for="sess in sessions" :key="sess.id" class="flex items-start justify-between gap-3 py-2">
            <div class="min-w-0"><p class="truncate font-medium">{{ sess.user_agent || "未知客户端" }}<Badge v-if="sess.current" tone="success" class="ml-1">当前</Badge></p><p class="text-xs text-neutral-500">{{ sess.ip || "未知来源" }} · 最近活动 {{ new Date(sess.last_seen_at).toLocaleString() }}</p></div>
            <Button variant="ghost" size="sm" :disabled="sess.current" @click="revokeSession(sess.id)">撤销</Button>
          </li>
        </ul>
      </Card>
    </template>

    <template v-else>
      <div class="grid gap-4 md:grid-cols-2">
        <Card>
          <h2 class="text-base font-semibold">账户</h2>
          <dl class="mt-3 space-y-2 text-sm">
            <div class="flex justify-between gap-2"><dt class="text-neutral-500">用户名</dt><dd class="font-mono">{{ me.username }}</dd></div>
            <div class="flex justify-between gap-2"><dt class="text-neutral-500">角色</dt><dd>{{ me.role === "admin" ? "管理员" : "用户" }}</dd></div>
            <div class="flex justify-between gap-2"><dt class="text-neutral-500">子域前缀</dt><dd class="font-mono">{{ me.subdomain_prefix || "未设置" }}</dd></div>
            <div class="flex justify-between gap-2"><dt class="text-neutral-500">有效期至</dt><dd>{{ me.expires_at ? new Date(me.expires_at).toLocaleString() : "不限" }}</dd></div>
            <div class="flex justify-between gap-2"><dt class="text-neutral-500">允许端口</dt><dd class="font-mono">{{ me.allowed_ports.length ? me.allowed_ports.join(", ") : "无固定端口" }}</dd></div>
          </dl>
        </Card>
        <Card>
          <h2 class="text-base font-semibold">权限与配额</h2>
          <dl class="mt-3 space-y-2 text-sm">
            <div class="flex justify-between gap-2"><dt class="text-neutral-500">HTTP 映射</dt><dd>{{ me.quotas.allow_http ? "允许" : "不允许" }}</dd></div>
            <div class="flex justify-between gap-2"><dt class="text-neutral-500">原生 TCP</dt><dd>{{ me.quotas.allow_tcp ? "允许" : "不允许" }}</dd></div>
            <div class="flex justify-between gap-2"><dt class="text-neutral-500">并发连接</dt><dd>{{ me.quotas.max_connections }}</dd></div>
            <div class="flex justify-between gap-2"><dt class="text-neutral-500">映射数量</dt><dd>{{ me.quotas.max_mappings }}</dd></div>
          </dl>
          <p class="mt-3 text-xs text-neutral-500">权限、有效期和端口由管理员在管理面板配置。</p>
        </Card>
      </div>
      <PwaInstallCard />
    </template>
  </div>
</template>
