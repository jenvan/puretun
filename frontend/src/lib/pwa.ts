import { computed, ref } from "vue"

type InstallPromptEvent = Event & {
  prompt: () => Promise<void>
  userChoice: Promise<{ outcome: "accepted" | "dismissed" }>
}

const deferredPrompt = ref<InstallPromptEvent | null>(null)
const installed = ref(false)
const secure = ref(true)
const isIOS = ref(false)

if (typeof window !== "undefined") {
  secure.value = window.isSecureContext
  isIOS.value = /iPad|iPhone|iPod/.test(navigator.userAgent) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1)
  installed.value =
    window.matchMedia("(display-mode: standalone)").matches ||
    (navigator as Navigator & { standalone?: boolean }).standalone === true

  window.addEventListener("beforeinstallprompt", (event) => {
    event.preventDefault()
    deferredPrompt.value = event as InstallPromptEvent
  })
  window.addEventListener("appinstalled", () => {
    installed.value = true
    deferredPrompt.value = null
  })
  window.matchMedia("(display-mode: standalone)").addEventListener("change", (event) => {
    installed.value = event.matches
  })
}

export function setManifestToken(token?: string) {
  if (typeof document === "undefined") return
  const link = document.querySelector<HTMLLinkElement>('link[rel="manifest"]')
  if (!link) return
  link.href = token ? `/manifest.webmanifest?t=${encodeURIComponent(token)}` : "/manifest.webmanifest"
}

export function refreshPwaManifest(scopeSignature = "") {
  if (typeof document === "undefined") return
  const link = document.querySelector<HTMLLinkElement>('link[rel="manifest"]')
  if (!link) return
  const url = new URL(link.href, window.location.href)
  if (!url.searchParams.get("t")) return
  url.searchParams.set("v", scopeSignature)
  link.href = `${url.pathname}${url.search}`
}

export function usePwaInstall() {
  const canInstall = computed(() => !installed.value && !!deferredPrompt.value)

  async function install(): Promise<"accepted" | "dismissed" | "unavailable"> {
    const event = deferredPrompt.value
    if (!event) return "unavailable"
    await event.prompt()
    const choice = await event.userChoice
    deferredPrompt.value = null
    return choice.outcome
  }

  return { canInstall, installed, secure, isIOS, install }
}
