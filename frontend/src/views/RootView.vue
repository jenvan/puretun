<script setup lang="ts">
import { computed } from "vue"
import { state } from "@/lib/session"
import { isMarketingHost } from "@/lib/marketing"
import HomeView from "@/views/HomeView.vue"
import LandingView from "@/views/LandingView.vue"

// puretun.cn 的未登录访问显示介绍页；登录后和其他域名继续使用控制台首页。
const showLanding = computed(() => isMarketingHost() && !state.me)
</script>

<template>
  <LandingView v-if="showLanding" />
  <HomeView v-else />
</template>
