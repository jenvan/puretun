<script setup lang="ts">
import { onMounted, onUnmounted, ref } from "vue"
import {
  ArrowRight,
  Check,
  Database,
  Github,
  Globe,
  KeyRound,
  Layers,
  MonitorSmartphone,
  Moon,
  Network,
  Server,
  ShieldCheck,
  Sun,
  Terminal,
  Users,
  X,
} from "lucide-vue-next"
import BrandLogo from "@/components/BrandLogo.vue"
import { currentTheme, toggleTheme } from "@/lib/theme"

const theme = ref(currentTheme())
const previousTitle = document.title
type HeroStep = { command: string; output: string }
const heroSteps: HeroStep[] = [
  { command: "ssh -R mp-web:0:localhost:3000 alice@puretun.cn", output: "HTTP tunnel: https://web.puretun.cn" },
  { command: "ssh -R mp-db:0:localhost:3306 alice@puretun.cn", output: "TCP tunnel: puretun.cn:13306" },
]
const heroHistory = ref<HeroStep[]>([])
const heroStep = ref(0)
const heroTyped = ref("")
const heroOutputVisible = ref(false)
const mysqlVisible = ref(false)
let typingTimer: number | undefined
let outputTimer: number | undefined

function typeHeroStep() {
  const step = heroSteps[heroStep.value]
  let index = 0
  heroTyped.value = ""
  typingTimer = window.setInterval(() => {
    index += 1
    heroTyped.value = step.command.slice(0, index)
    if (index >= step.command.length) {
      window.clearInterval(typingTimer)
      typingTimer = undefined
      heroOutputVisible.value = true
      outputTimer = window.setTimeout(finishHeroStep, 600)
    }
  }, 20)
}

function finishHeroStep() {
  if (heroStep.value < heroSteps.length - 1) {
    heroHistory.value.push({ command: heroSteps[heroStep.value].command, output: heroSteps[heroStep.value].output })
    heroStep.value += 1
    heroTyped.value = ""
    heroOutputVisible.value = false
    typeHeroStep()
    return
  }
  mysqlVisible.value = true
}

const features = [
  {
    icon: Terminal,
    title: "零客户端",
    desc: "只用系统自带的 ssh -R 建立隧道，不需要安装 Agent、客户端程序或专用网络软件。",
  },
  {
    icon: Network,
    title: "多协议入口",
    desc: "HTTP/HTTPS、TCP 与 SSH/VNC/RDP 统一管理；浏览器、ssh -L 或本地客户端都能接入。",
  },
  {
    icon: KeyRound,
    title: "映射级访问密钥",
    desc: "分享一把只属于单个映射的 SSH 公钥，对方无需 PureTun 账号，也不能访问其他映射。",
  },
  {
    icon: ShieldCheck,
    title: "安全默认",
    desc: "私有 HTTP、TOTP、公钥认证、可选的仅 SSH TCP 转发，以及严格的映射归属校验。",
  },
  {
    icon: Users,
    title: "可运营的管理面",
    desc: "用户、配额、端口授权、审计、流量、备份恢复和证书热加载都集中在管理后台。",
  },
  {
    icon: MonitorSmartphone,
    title: "PWA 与自托管",
    desc: "可安装到桌面并在手机上管理；单二进制、SQLite、Docker Compose 与 systemd 均可部署。",
  },
]

const accessRows = [
  { label: "映射所有者", detail: "自己的账号公钥 / 密码", allowed: true, note: "访问自己的映射" },
  { label: "映射级访问公钥", detail: "只能访问所属映射", allowed: true, note: "无 shell / -R / 出站" },
  { label: "其他用户", detail: "不共享映射访问权", allowed: false, note: "拒绝" },
  { label: "管理员", detail: "不绕过私有映射归属", allowed: false, note: "拒绝" },
]

const deployChips = ["单二进制", "SQLite", "Docker Compose", "systemd", "HTTPS 热加载"]

const flowCode = `# A 机器：发布内网服务
ssh -T -p 42222 alice@puretun.cn \\
  -R mp-db:0:localhost:3306

# B 机器：不开放公网端口，只做 SSH 本地转发
ssh -N -p 42222 alice@puretun.cn \\
  -L 13306:mp-db:3306

mysql -h 127.0.0.1 -P 13306 -u root -p`

const deployCode = `# 单二进制
make web-build && make build
./bin/puretun serve

# 或使用已发布镜像
docker compose -f compose.prod.yaml up -d`

function switchTheme() {
  theme.value = toggleTheme()
}

onMounted(() => {
  document.title = "PureTun · 零客户端 SSH 内网穿透"
  if (window.matchMedia("(prefers-reduced-motion: reduce)").matches) {
    heroHistory.value = heroSteps.slice(0, -1).map((step) => ({ ...step }))
    heroStep.value = heroSteps.length - 1
    heroTyped.value = heroSteps[heroStep.value].command
    heroOutputVisible.value = true
    mysqlVisible.value = true
    return
  }
  typeHeroStep()
})

onUnmounted(() => {
  document.title = previousTitle
  if (typingTimer !== undefined) window.clearInterval(typingTimer)
  if (outputTimer !== undefined) window.clearTimeout(outputTimer)
})
</script>

<template>
  <div class="min-h-screen scroll-smooth bg-white text-neutral-900 dark:bg-[#070b12] dark:text-neutral-100">
    <header class="sticky top-0 z-30 border-b border-white/10 bg-[#07111f]/90 text-white backdrop-blur">
      <div class="mx-auto flex h-16 max-w-7xl items-center justify-between gap-4 px-5 sm:px-6">
        <RouterLink to="/" class="shrink-0" aria-label="PureTun 首页">
          <BrandLogo :size="28" class="text-white" />
        </RouterLink>

        <nav class="hidden items-center gap-7 text-sm text-white/55 md:flex" aria-label="首页导航">
          <a href="#features" class="transition-colors hover:text-white">功能</a>
          <a href="#flow" class="transition-colors hover:text-white">使用流程</a>
          <a href="#security" class="transition-colors hover:text-white">安全</a>
          <a href="#deploy" class="transition-colors hover:text-white">部署</a>
        </nav>

        <div class="flex items-center gap-1.5 sm:gap-2">
          <a
            href="https://github.com/jenvan/puretun"
            target="_blank"
            rel="noopener noreferrer"
            class="hidden rounded-lg p-2 text-white/60 transition-colors hover:bg-white/10 hover:text-white sm:inline-flex"
            aria-label="GitHub 仓库"
            title="GitHub 仓库"
          >
            <Github class="h-4 w-4" />
          </a>
          <button
            type="button"
            class="rounded-lg p-2 text-white/60 transition-colors hover:bg-white/10 hover:text-white"
            :aria-label="theme === 'dark' ? '切换到浅色主题' : '切换到深色主题'"
            @click="switchTheme"
          >
            <Sun v-if="theme === 'dark'" class="h-4 w-4" />
            <Moon v-else class="h-4 w-4" />
          </button>
          <RouterLink
            to="/login"
            class="inline-flex h-9 items-center gap-1.5 rounded-lg bg-white px-3 text-sm font-medium text-[#07111f] transition-colors hover:bg-blue-50"
          >
            登录控制台
            <ArrowRight class="h-3.5 w-3.5" />
          </RouterLink>
        </div>
      </div>
    </header>

    <main>
      <section class="relative overflow-hidden bg-[#07111f] text-white">
        <div class="pointer-events-none absolute -left-40 top-0 h-[32rem] w-[32rem] rounded-full bg-blue-600/25 blur-3xl" />
        <div class="pointer-events-none absolute -right-20 bottom-0 h-[28rem] w-[28rem] rounded-full bg-cyan-500/15 blur-3xl" />
        <div class="pointer-events-none absolute inset-0 opacity-[0.08] [background-image:linear-gradient(rgba(255,255,255,.6)_1px,transparent_1px),linear-gradient(90deg,rgba(255,255,255,.6)_1px,transparent_1px)] [background-size:48px_48px]" />

        <div class="relative mx-auto grid max-w-7xl items-center gap-14 px-5 pb-20 pt-14 sm:px-6 lg:grid-cols-[1.05fr_.95fr] lg:pb-28 lg:pt-20">
          <div>
            <p class="inline-flex items-center gap-2 rounded-full border border-white/10 bg-white/[0.04] px-3 py-1 text-[11px] font-medium uppercase tracking-[0.18em] text-cyan-300">
              <span class="h-1.5 w-1.5 rounded-full bg-cyan-300 shadow-[0_0_10px_rgba(103,232,249,0.9)]" />
              Zero-client SSH tunnel
            </p>
            <h1 class="mt-6 text-4xl font-semibold leading-[1.08] tracking-[-0.045em] sm:text-5xl lg:text-[4rem]">
              把内网服务，<br />
              <span class="bg-gradient-to-r from-blue-300 via-cyan-300 to-emerald-300 bg-clip-text text-transparent">安全地</span>接到公网。
            </h1>
            <p class="mt-6 max-w-2xl text-base leading-7 text-white/60">
              PureTun 是自托管的零客户端内网穿透平台。用系统自带的 SSH，把 HTTP、TCP、SSH、VNC、RDP 服务送到公网，同时保留权限、配额、审计和安全边界。
            </p>
            <div class="mt-8 flex flex-wrap gap-3">
              <RouterLink
                to="/login"
                class="inline-flex h-11 items-center gap-2 rounded-xl bg-blue-500 px-5 text-sm font-medium text-white shadow-lg shadow-blue-500/25 transition-colors hover:bg-blue-400"
              >
                登录控制台
                <ArrowRight class="h-4 w-4" />
              </RouterLink>
              <a
                href="#features"
                class="inline-flex h-11 items-center gap-2 rounded-xl border border-white/15 px-5 text-sm font-medium text-white/80 transition-colors hover:border-white/30 hover:bg-white/5 hover:text-white"
              >
                了解功能
              </a>
            </div>
            <dl class="mt-10 grid max-w-lg grid-cols-3 gap-4 border-t border-white/10 pt-6">
              <div>
                <dd class="text-2xl font-semibold tracking-tight">0</dd>
                <dt class="mt-1 text-xs text-white/45">专用客户端</dt>
              </div>
              <div>
                <dd class="text-2xl font-semibold tracking-tight">5</dd>
                <dt class="mt-1 text-xs text-white/45">映射协议入口</dt>
              </div>
              <div>
                <dd class="text-2xl font-semibold tracking-tight">1</dd>
                <dt class="mt-1 text-xs text-white/45">Go 单二进制</dt>
              </div>
            </dl>
          </div>

          <div class="relative mx-auto w-full max-w-[34rem]">
            <div class="absolute -inset-8 rounded-full bg-blue-500/10 blur-3xl" />
            <div class="relative overflow-hidden rounded-[2rem] border border-white/10 bg-white/[0.04] p-3 shadow-[0_30px_90px_-35px_rgba(0,0,0,0.95)]">
              <div class="rounded-[1.5rem] border border-white/10 bg-[#091525] p-4">
                <div class="flex items-center justify-between gap-3 border-b border-white/10 pb-3">
                  <div class="flex items-center gap-1.5" aria-hidden="true">
                    <span class="h-2 w-2 rounded-full bg-rose-400/70" />
                    <span class="h-2 w-2 rounded-full bg-amber-300/70" />
                    <span class="h-2 w-2 rounded-full bg-emerald-400/70" />
                  </div>
                  <span class="inline-flex items-center gap-1.5 rounded-full border border-white/10 px-2 py-0.5 text-[10px] text-white/40">
                    <span class="h-1.5 w-1.5 rounded-full bg-emerald-400" /> tunnel active
                  </span>
                </div>

                <div class="mt-4 grid items-stretch gap-2 sm:grid-cols-[1fr_auto_1.15fr_auto_1fr]">
                  <div class="rounded-xl border border-white/10 bg-white/[0.03] p-3">
                    <div class="flex items-center gap-1.5 text-xs font-medium text-white/80">
                      <Database class="h-3.5 w-3.5 text-cyan-300" /> 内网服务
                    </div>
                    <p class="mt-2 text-[10px] leading-4 text-white/40">MySQL · Web · RDP</p>
                    <span class="mt-3 inline-block rounded bg-white/5 px-1.5 py-0.5 text-[9px] text-white/35">A 机器</span>
                  </div>
                  <div class="hidden items-center justify-center gap-1 text-[9px] text-white/35 sm:flex">
                    <span>SSH -R</span>
                    <ArrowRight class="h-3.5 w-3.5" />
                  </div>
                  <div class="rounded-xl border border-cyan-300/25 bg-cyan-300/[0.07] p-3">
                    <div class="flex items-center gap-1.5 text-xs font-medium text-white/90">
                      <BrandLogo :size="17" class="text-white" />
                    </div>
                    <p class="mt-2 text-[10px] leading-4 text-white/45">SSH 接入 · 鉴权</p>
                    <span class="mt-3 inline-block rounded bg-white/5 px-1.5 py-0.5 text-[9px] text-white/35">服务端</span>
                  </div>
                  <div class="hidden items-center justify-center gap-1 text-[9px] text-white/35 sm:flex">
                    <span>HTTPS / TCP</span>
                    <ArrowRight class="h-3.5 w-3.5" />
                  </div>
                  <div class="rounded-xl border border-white/10 bg-white/[0.03] p-3">
                    <div class="flex items-center gap-1.5 text-xs font-medium text-white/90">
                      <Globe class="h-3.5 w-3.5 text-cyan-300" /> 外部访问
                    </div>
                    <p class="mt-2 text-[10px] leading-4 text-white/40">浏览器 · 客户端</p>
                    <span class="mt-3 inline-block rounded bg-white/5 px-1.5 py-0.5 text-[9px] text-white/35">B 机器</span>
                  </div>
                </div>

                <div class="mt-4 min-h-[7rem] rounded-xl border border-white/10 bg-[#07111f] p-3 font-mono text-[10px] leading-5 text-white/55">
                  <template v-for="entry in heroHistory" :key="entry.command">
                    <p class="break-all">
                      <span class="text-cyan-300">$</span> {{ entry.command }}
                    </p>
                    <p class="text-emerald-300/80">{{ entry.output }}</p>
                  </template>
                  <p class="break-all">
                    <span class="text-cyan-300">$</span> {{ heroTyped }}<span class="ml-0.5 inline-block h-3 w-1.5 translate-y-0.5 animate-pulse bg-cyan-300" aria-hidden="true" />
                  </p>
                  <p v-if="heroOutputVisible" class="text-emerald-300/80">{{ heroSteps[heroStep].output }}</p>
                </div>
              </div>
            </div>

            <Transition name="mysql-card">
              <div v-if="mysqlVisible" class="absolute -bottom-5 -right-2 hidden rounded-2xl border border-white/10 bg-[#0b1a2e]/95 p-3 shadow-2xl sm:block">
                <div class="flex items-center gap-2 text-[10px] text-white/45">
                  <Terminal class="h-3.5 w-3.5" /> MySQL 客户端
                </div>
                <p class="mt-1 font-mono text-[11px] text-white/80">mysql -h puretun.cn -P 13306</p>
              </div>
            </Transition>
          </div>
        </div>
      </section>

      <section id="features" class="scroll-mt-24 py-20">
        <div class="mx-auto max-w-7xl px-5 sm:px-6">
          <div class="max-w-2xl">
            <p class="text-xs font-semibold uppercase tracking-[0.22em] text-blue-600 dark:text-blue-400">核心能力</p>
            <h2 class="mt-3 text-3xl font-semibold leading-tight tracking-[-0.035em] sm:text-4xl">
              不止是端口映射，<br />是一套可管理的访问入口。
            </h2>
            <p class="mt-4 text-sm leading-7 text-neutral-500 dark:text-neutral-400">
              从发布第一条隧道，到团队共享、日常运维和审计，所有关键动作都在同一个自托管平台内完成。
            </p>
          </div>

          <div class="mt-10 grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            <article
              v-for="feature in features"
              :key="feature.title"
              class="rounded-2xl border border-neutral-200 bg-white p-6 shadow-sm transition-shadow hover:shadow-lg dark:border-white/10 dark:bg-[#0b1220]"
            >
              <span class="grid h-10 w-10 place-items-center rounded-xl bg-blue-50 text-blue-600 dark:bg-blue-950 dark:text-blue-300">
                <component :is="feature.icon" class="h-5 w-5" />
              </span>
              <h3 class="mt-4 text-base font-semibold">{{ feature.title }}</h3>
              <p class="mt-2 text-sm leading-6 text-neutral-500 dark:text-neutral-400">{{ feature.desc }}</p>
            </article>
          </div>
        </div>
      </section>

      <section id="flow" class="scroll-mt-24 border-y border-neutral-200 bg-[#f5f7fb] py-20 dark:border-white/10 dark:bg-[#080e19]">
        <div class="mx-auto grid max-w-7xl gap-12 px-5 sm:px-6 lg:grid-cols-[.9fr_1.1fr] lg:items-center">
          <div>
            <p class="text-xs font-semibold uppercase tracking-[0.22em] text-blue-600 dark:text-blue-400">使用流程</p>
            <h2 class="mt-3 text-3xl font-semibold leading-tight tracking-[-0.035em] sm:text-4xl">
              一条 SSH 命令，<br />完成发布。
            </h2>
            <p class="mt-4 text-sm leading-7 text-neutral-500 dark:text-neutral-400">
              服务端不保存客户端内网目标，发布端和访问端都只需要标准 OpenSSH。
            </p>
            <ol class="mt-8 space-y-5">
              <li class="flex gap-3">
                <span class="grid h-7 w-7 shrink-0 place-items-center rounded-full bg-blue-600 text-xs font-semibold text-white">1</span>
                <div>
                  <h3 class="text-sm font-semibold">声明映射</h3>
                  <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-neutral-400">选择 HTTP 或 TCP，声明目标端口；系统生成唯一的映射 ID。</p>
                </div>
              </li>
              <li class="flex gap-3">
                <span class="grid h-7 w-7 shrink-0 place-items-center rounded-full bg-blue-600 text-xs font-semibold text-white">2</span>
                <div>
                  <h3 class="text-sm font-semibold">发布内网服务</h3>
                  <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-neutral-400">在 A 机器执行一条 ssh -R 命令，无需安装专用客户端。</p>
                </div>
              </li>
              <li class="flex gap-3">
                <span class="grid h-7 w-7 shrink-0 place-items-center rounded-full bg-blue-600 text-xs font-semibold text-white">3</span>
                <div>
                  <h3 class="text-sm font-semibold">按协议安全访问</h3>
                  <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-neutral-400">HTTP 直接打开，TCP 用 ssh -L，也可以分享只属于该映射的访问公钥。</p>
                </div>
              </li>
            </ol>
          </div>

          <div class="overflow-hidden rounded-2xl border border-white/10 bg-[#07111f] p-3 text-white shadow-[0_25px_70px_-35px_rgba(0,0,0,0.8)]">
            <div class="flex items-center justify-between border-b border-white/10 px-2 pb-3">
              <div class="flex items-center gap-1.5" aria-hidden="true">
                <span class="h-2 w-2 rounded-full bg-rose-400/70" />
                <span class="h-2 w-2 rounded-full bg-amber-300/70" />
                <span class="h-2 w-2 rounded-full bg-emerald-400/70" />
              </div>
              <span class="font-mono text-[10px] text-white/35">alice@puretun.cn</span>
            </div>
            <pre class="overflow-x-auto p-3 font-mono text-[11px] leading-6 text-white/65"><code>{{ flowCode }}</code></pre>
          </div>
        </div>
      </section>

      <section id="security" class="scroll-mt-24 py-20">
        <div class="mx-auto max-w-7xl px-5 sm:px-6">
          <div class="relative overflow-hidden rounded-[2rem] bg-[#081120] p-6 text-white sm:p-10 lg:p-12">
            <div class="pointer-events-none absolute -right-24 top-0 h-80 w-80 rounded-full bg-blue-600/20 blur-3xl" />
            <div class="pointer-events-none absolute -bottom-24 left-0 h-72 w-72 rounded-full bg-cyan-500/10 blur-3xl" />
            <div class="relative grid gap-10 lg:grid-cols-[.95fr_1.05fr] lg:items-center">
              <div>
                <p class="text-xs font-semibold uppercase tracking-[0.22em] text-cyan-300">安全边界</p>
                <h2 class="mt-3 text-3xl font-semibold leading-tight tracking-[-0.035em] sm:text-4xl">访问权，<br />只交给正确的人。</h2>
                <p class="mt-4 max-w-lg text-sm leading-7 text-white/55">
                  PureTun 不只关注“连得上”，也关注谁可以访问、能访问到哪里，以及访问记录是否可追溯。
                </p>
                <ul class="mt-6 space-y-3 text-sm text-white/70">
                  <li class="flex items-start gap-2.5"><Check class="mt-0.5 h-4 w-4 shrink-0 text-emerald-300" /> HTTP 映射默认仅所有者，匿名访问需显式开启</li>
                  <li class="flex items-start gap-2.5"><Check class="mt-0.5 h-4 w-4 shrink-0 text-emerald-300" /> TCP 可关闭公网端口，只走 SSH 本地转发</li>
                  <li class="flex items-start gap-2.5"><Check class="mt-0.5 h-4 w-4 shrink-0 text-emerald-300" /> 映射级访问公钥不能 shell、-R、出站或访问其他映射</li>
                  <li class="flex items-start gap-2.5"><Check class="mt-0.5 h-4 w-4 shrink-0 text-emerald-300" /> TOTP、会话撤销、权限配额与审计日志</li>
                </ul>
              </div>

              <div class="rounded-2xl border border-white/10 bg-white/[0.04] p-4 sm:p-5">
                <div class="flex items-center justify-between gap-3 border-b border-white/10 pb-4">
                  <div>
                    <h3 class="text-sm font-semibold">访问矩阵</h3>
                    <p class="mt-1 text-[11px] text-white/40">默认不开放，必须显式授权</p>
                  </div>
                  <ShieldCheck class="h-5 w-5 text-cyan-300" />
                </div>
                <ul class="divide-y divide-white/10">
                  <li v-for="row in accessRows" :key="row.label" class="flex items-center justify-between gap-4 py-3.5">
                    <div class="min-w-0">
                      <p class="text-sm text-white/85">{{ row.label }}</p>
                      <p class="mt-0.5 text-[11px] text-white/40">{{ row.detail }}</p>
                    </div>
                    <span
                      class="inline-flex shrink-0 items-center gap-1 rounded-full px-2 py-1 text-[10px] font-medium"
                      :class="row.allowed ? 'bg-emerald-400/10 text-emerald-300' : 'bg-white/5 text-white/40'"
                    >
                      <component :is="row.allowed ? Check : X" class="h-3 w-3" />
                      {{ row.allowed ? row.note : "拒绝" }}
                    </span>
                  </li>
                </ul>
              </div>
            </div>
          </div>
        </div>
      </section>

      <section id="deploy" class="scroll-mt-24 border-t border-neutral-200 py-20 dark:border-white/10">
        <div class="mx-auto grid max-w-7xl gap-10 px-5 sm:px-6 lg:grid-cols-[.9fr_1.1fr] lg:items-center">
          <div>
            <p class="text-xs font-semibold uppercase tracking-[0.22em] text-blue-600 dark:text-blue-400">部署就绪</p>
            <h2 class="mt-3 text-3xl font-semibold leading-tight tracking-[-0.035em] sm:text-4xl">自托管，<br />不被云平台绑定。</h2>
            <p class="mt-4 max-w-xl text-sm leading-7 text-neutral-500 dark:text-neutral-400">
              单机即可运行，数据留在自己的服务器。Docker Compose、systemd 和反向代理部署方式都已准备好。
            </p>
            <div class="mt-6 flex flex-wrap gap-2">
              <span
                v-for="chip in deployChips"
                :key="chip"
                class="rounded-full border border-neutral-200 bg-neutral-50 px-3 py-1 text-[11px] text-neutral-500 dark:border-white/10 dark:bg-white/[0.03] dark:text-neutral-400"
              >
                {{ chip }}
              </span>
            </div>
            <div class="mt-7 flex flex-wrap gap-3">
              <a
                href="https://github.com/jenvan/puretun/blob/main/README.md"
                target="_blank"
                rel="noopener noreferrer"
                class="inline-flex h-10 items-center gap-2 rounded-lg border border-neutral-300 px-4 text-sm font-medium text-neutral-700 transition-colors hover:bg-neutral-100 dark:border-white/15 dark:text-neutral-200 dark:hover:bg-white/5"
              >
                <Github class="h-4 w-4" /> 阅读部署文档
              </a>
              <a
                href="https://github.com/jenvan/puretun/blob/main/docs/OPERATIONS.md"
                target="_blank"
                rel="noopener noreferrer"
                class="inline-flex h-10 items-center gap-2 rounded-lg px-4 text-sm font-medium text-blue-600 transition-colors hover:bg-blue-50 dark:text-blue-400 dark:hover:bg-blue-950"
              >
                操作手册 <ArrowRight class="h-4 w-4" />
              </a>
            </div>
          </div>

          <div class="overflow-hidden rounded-2xl border border-white/10 bg-[#07111f] p-3 text-white shadow-[0_25px_70px_-35px_rgba(0,0,0,0.8)]">
            <div class="flex items-center justify-between border-b border-white/10 px-2 pb-3">
              <div class="flex items-center gap-1.5" aria-hidden="true">
                <span class="h-2 w-2 rounded-full bg-rose-400/70" />
                <span class="h-2 w-2 rounded-full bg-amber-300/70" />
                <span class="h-2 w-2 rounded-full bg-emerald-400/70" />
              </div>
              <span class="flex items-center gap-1.5 font-mono text-[10px] text-white/35"><Server class="h-3 w-3" /> deploy.sh</span>
            </div>
            <pre class="overflow-x-auto p-3 font-mono text-[11px] leading-6 text-white/65"><code>{{ deployCode }}</code></pre>
          </div>
        </div>
      </section>

      <section class="px-5 pb-20 sm:px-6">
        <div class="mx-auto max-w-7xl overflow-hidden rounded-[2rem] bg-gradient-to-r from-blue-600 via-blue-500 to-cyan-500 p-8 text-white shadow-[0_30px_80px_-45px_rgba(37,99,235,0.8)] sm:p-10">
          <div class="flex flex-col justify-between gap-6 sm:flex-row sm:items-center">
            <div>
              <p class="text-xs font-medium uppercase tracking-[0.2em] text-white/70">PureTun · 纯洞</p>
              <h2 class="mt-2 text-2xl font-semibold tracking-[-0.03em] sm:text-3xl">把下一台内网服务接进来。</h2>
              <p class="mt-2 max-w-xl text-sm leading-6 text-white/75">登录控制台，创建第一条映射；用系统 SSH 就能完成发布。</p>
            </div>
            <RouterLink
              to="/login"
              class="inline-flex h-11 shrink-0 items-center justify-center gap-2 rounded-xl bg-white px-5 text-sm font-medium text-blue-700 shadow-lg shadow-blue-900/20 transition-colors hover:bg-blue-50"
            >
              登录控制台
              <ArrowRight class="h-4 w-4" />
            </RouterLink>
          </div>
        </div>
      </section>
    </main>

    <footer class="border-t border-neutral-200 py-8 dark:border-white/10">
      <div class="mx-auto flex max-w-7xl flex-col gap-4 px-5 text-xs text-neutral-400 sm:flex-row sm:items-center sm:justify-between sm:px-6">
        <div class="flex items-center gap-3">
          <BrandLogo :size="22" />
          <span>零客户端 SSH 内网穿透</span>
        </div>
        <div class="flex flex-wrap items-center gap-5">
          <a href="https://github.com/jenvan/puretun" target="_blank" rel="noopener noreferrer" class="transition-colors hover:text-neutral-700 dark:hover:text-neutral-200">GitHub</a>
          <a href="https://github.com/jenvan/puretun/blob/main/README.md" target="_blank" rel="noopener noreferrer" class="transition-colors hover:text-neutral-700 dark:hover:text-neutral-200">部署文档</a>
          <a href="https://github.com/jenvan/puretun/blob/main/docs/OPERATIONS.md" target="_blank" rel="noopener noreferrer" class="transition-colors hover:text-neutral-700 dark:hover:text-neutral-200">操作手册</a>
          <span>SSH · HTTP · TCP · RDP</span>
        </div>
      </div>
    </footer>
  </div>
</template>

<style scoped>
.mysql-card-enter-active {
  transition: opacity 0.45s ease, transform 0.45s ease;
}

.mysql-card-enter-from {
  opacity: 0;
  transform: translateY(8px);
}
</style>
