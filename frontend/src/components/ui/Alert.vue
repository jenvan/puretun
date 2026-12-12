<script setup lang="ts">
withDefaults(defineProps<{ tone?: "info" | "success" | "error" }>(), { tone: "info" })
</script>

<template>
  <div
    :class="[
      'rounded-md border px-3 py-2 text-sm',
      tone === 'error'
        ? 'border-red-200 bg-red-50 text-red-700 dark:border-red-900 dark:bg-red-950 dark:text-red-200'
        : tone === 'success'
          ? 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-900 dark:bg-emerald-950 dark:text-emerald-200'
          : 'border-neutral-200 bg-neutral-50 text-neutral-700 dark:border-neutral-800 dark:bg-neutral-900 dark:text-neutral-200',
    ]"
  >
    <slot />
  </div>
</template>
