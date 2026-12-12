<script setup lang="ts">
import { computed } from "vue"
const props = withDefaults(defineProps<{ tone?: "neutral" | "success" | "warning" | "danger" }>(), { tone: "neutral" })
const cls = computed(
  () =>
    ({
      neutral: "bg-neutral-100 text-neutral-700 dark:bg-neutral-800 dark:text-neutral-200",
      success: "bg-emerald-100 text-emerald-800 dark:bg-emerald-900 dark:text-emerald-200",
      warning: "bg-amber-100 text-amber-800 dark:bg-amber-900 dark:text-amber-200",
      danger: "bg-red-100 text-red-800 dark:bg-red-900 dark:text-red-200",
    })[props.tone],
)
</script>

<template>
  <span :class="['inline-flex items-center rounded-full px-2 py-0.5 text-xs font-medium', cls]"><slot /></span>
</template>
