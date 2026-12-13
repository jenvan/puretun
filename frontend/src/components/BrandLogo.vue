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
      <svg viewBox="0 0 32 32" fill="none" class="relative h-[70%] w-[70%]">
        <path
          d="M18.8 3.4 7.7 17.8c-.5.7 0 1.6.9 1.6h5.1l-1.6 8.8c-.2.9.9 1.5 1.5.8l11.1-14.4c.5-.7 0-1.6-.9-1.6h-5.2l1.4-8.4c.1-.9-.9-1.5-1.5-.8Z"
          fill="white"
          stroke="white"
          stroke-width="1.1"
          stroke-linejoin="round"
        />
      </svg>
    </span>
    <span v-if="wordmark" class="text-[1.05em] font-semibold tracking-[-0.03em]">PureTun</span>
  </span>
</template>
