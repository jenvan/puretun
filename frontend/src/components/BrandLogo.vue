<script setup lang="ts">
withDefaults(
  defineProps<{
    size?: number
    wordmark?: boolean
  }>(),
  { size: 28, wordmark: true },
)
</script>

<template>
  <span class="inline-flex select-none items-center gap-2.5" aria-label="PureTun">
    <span
      class="relative grid shrink-0 place-items-center overflow-hidden rounded-[30%] bg-gradient-to-br from-blue-600 via-blue-500 to-cyan-400 shadow-[0_6px_18px_-6px_rgba(37,99,235,0.65)]"
      :style="{ width: `${size}px`, height: `${size}px` }"
      aria-hidden="true"
    >
      <span class="absolute inset-0 bg-[radial-gradient(circle_at_28%_18%,rgba(255,255,255,0.42),transparent_45%)]" />
      <svg viewBox="0 0 32 32" fill="none" class="relative h-[72%] w-[72%]">
        <path d="M6.5 25.5V16a9.5 9.5 0 0 1 19 0v9.5" stroke="white" stroke-width="2.7" stroke-linecap="round" />
        <path d="M12.3 25.5v-9.3a3.7 3.7 0 0 1 7.4 0v9.3" stroke="white" stroke-width="2.2" stroke-linecap="round" opacity="0.72" />
        <path d="M4.8 25.5h22.4" stroke="white" stroke-width="2.1" stroke-linecap="round" opacity="0.5" />
        <circle cx="16" cy="16.6" r="1.25" fill="#cffafe" />
      </svg>
    </span>
    <span v-if="wordmark" class="text-[1.05em] font-semibold tracking-[-0.03em]">PureTun</span>
  </span>
</template>
