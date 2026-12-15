<script setup lang="ts">
const model = defineModel<boolean>({ default: false })
withDefaults(defineProps<{ disabled?: boolean; label?: string }>(), { disabled: false, label: "" })
</script>

<template>
  <button
    type="button"
    role="switch"
    :aria-checked="model"
    :aria-label="label"
    :disabled="disabled"
    class="relative inline-flex h-5 w-9 shrink-0 items-center rounded-full transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-blue-500/40 disabled:cursor-not-allowed disabled:opacity-50"
    :class="model ? 'bg-blue-600 dark:bg-blue-500' : 'bg-neutral-300 dark:bg-neutral-700'"
    @click="model = !model"
  >
    <span
      class="inline-block h-4 w-4 transform rounded-full bg-white shadow-sm transition-transform"
      :class="model ? 'translate-x-4' : 'translate-x-0.5'"
    />
  </button>
</template>
