import { createRouter, createWebHistory } from "vue-router"
import { refreshMe, state } from "@/lib/session"
import { isMarketingHost } from "@/lib/marketing"

const marketingHome = isMarketingHost()

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: "/", name: "home", component: () => import("@/views/RootView.vue"), meta: marketingHome ? {} : { auth: true } },
    { path: "/mappings", name: "mappings", component: () => import("@/views/MappingsView.vue"), meta: { auth: true } },
    { path: "/ssh/:id", name: "ssh", component: () => import("@/views/SshView.vue"), meta: { auth: true, fullscreen: true } },
    { path: "/rdp/:id", name: "rdp", component: () => import("@/views/RdpView.vue"), meta: { auth: true, fullscreen: true } },
    { path: "/vnc/:id", name: "vnc", component: () => import("@/views/VncView.vue"), meta: { auth: true, fullscreen: true } },
    { path: "/open/:id", name: "open", component: () => import("@/views/OpenView.vue"), meta: { auth: true, fullscreen: true } },
    { path: "/admin", name: "admin", component: () => import("@/views/AdminView.vue"), meta: { auth: true, admin: true } },
    { path: "/dashboard", redirect: "/" },
    { path: "/settings", name: "settings", component: () => import("@/views/SettingsView.vue"), meta: { auth: true } },
    { path: "/login", name: "login", component: () => import("@/views/LoginView.vue"), meta: { bare: true } },
    { path: "/setup", name: "setup", component: () => import("@/views/SetupView.vue"), meta: { bare: true } },
    { path: "/:pathMatch(.*)*", name: "not-found", component: () => import("@/views/NotFoundView.vue") },
  ],
})

router.beforeEach(async (to) => {
  if (!state.loaded) await refreshMe()
  if (state.needsSetup) {
    return to.name === "setup" ? true : { name: "setup" }
  }
  if (to.name === "setup") return { name: "home" }
  if (marketingHome && to.name === "home" && state.me?.pending_totp) return { name: "login", query: { step: "totp" } }
  if (to.meta.auth) {
    if (!state.me) return { name: "login", query: { redirect: to.fullPath } }
    if (state.me.pending_totp) return { name: "login", query: { step: "totp" } }
  }
  if ((to.name === "login" || to.name === "setup") && state.me) {
    if (to.name === "login" && state.me.pending_totp) return true
    return { name: "home" }
  }
  return true
})

export default router
