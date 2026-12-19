import { createApp } from "vue"
import App from "./App.vue"
import router from "./router"
import "./style.css"
import "@/lib/pwa"
import { loadMarketingConfig } from "@/lib/marketing"

async function bootstrap() {
  await loadMarketingConfig()
  createApp(App).use(router).mount("#app")
}

void bootstrap()

if ("serviceWorker" in navigator && import.meta.env.PROD) {
  window.addEventListener("load", () => {
    navigator.serviceWorker.register("/sw.js", { scope: "/" }).catch(() => {})
  })
}
