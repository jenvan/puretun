import { createRouter, createWebHistory } from "vue-router"
import { refreshMe, state } from "@/lib/session"

const router = createRouter({
  history: createWebHistory(),
  routes: [
    { path: "/", name: "dashboard", component: () => import("@/views/DashboardView.vue"), meta: { auth: true } },
    { path: "/mappings", name: "mappings", component: () => import("@/views/MappingsView.vue"), meta: { auth: true } },
    { path: "/ssh/:id", name: "ssh", component: () => import("@/views/SshView.vue"), meta: { auth: true, fullscreen: true } },
    { path: "/rdp/:id", name: "rdp", component: () => import("@/views/RdpView.vue"), meta: { auth: true, fullscreen: true } },
    { path: "/vnc/:id", name: "vnc", component: () => import("@/views/VncView.vue"), meta: { auth: true, fullscreen: true } },
    { path: "/admin", name: "admin", component: () => import("@/views/AdminView.vue"), meta: { auth: true, admin: true } },
    { path: "/settings", name: "settings", component: () => import("@/views/SettingsView.vue"), meta: { auth: true } },
    { path: "/login", name: "login", component: () => import("@/views/LoginView.vue") },
    { path: "/setup", name: "setup", component: () => import("@/views/SetupView.vue") },
    { path: "/:pathMatch(.*)*", name: "not-found", component: () => import("@/views/NotFoundView.vue") },
  ],
})

router.beforeEach(async (to) => {
  if (!state.loaded) await refreshMe()
  if (state.needsSetup) {
    return to.name === "setup" ? true : { name: "setup" }
  }
  if (to.name === "setup") return { name: "dashboard" }
  if (to.meta.auth) {
    if (!state.me) return { name: "login", query: { redirect: to.fullPath } }
    if (state.me.pending_totp) return { name: "login", query: { step: "totp" } }
  }
  if ((to.name === "login" || to.name === "setup") && state.me) return { name: "dashboard" }
  return true
})

export default router
