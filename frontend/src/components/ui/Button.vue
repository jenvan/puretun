<script setup lang="ts">
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "@/lib/utils"

const variants = cva(
  "inline-flex items-center justify-center gap-2 rounded-lg text-sm font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-blue-500/40 disabled:pointer-events-none disabled:opacity-50",
  {
    variants: {
      variant: {
        default: "bg-blue-600 text-white shadow-sm shadow-blue-600/20 hover:bg-blue-500 dark:bg-blue-500 dark:hover:bg-blue-400",
        secondary: "bg-blue-50 text-blue-700 hover:bg-blue-100 dark:bg-blue-950 dark:text-blue-300 dark:hover:bg-blue-900",
        outline: "border border-neutral-300 bg-transparent hover:bg-neutral-100 dark:border-neutral-700 dark:hover:bg-neutral-800",
        ghost: "hover:bg-neutral-100 dark:hover:bg-neutral-800",
        destructive: "bg-red-600 text-white hover:bg-red-500",
      },
      size: { default: "h-9 px-4", sm: "h-8 px-3 text-xs", icon: "h-9 w-9" },
    },
    defaultVariants: { variant: "default", size: "default" },
  },
)

type Props = {
  variant?: VariantProps<typeof variants>["variant"]
  size?: VariantProps<typeof variants>["size"]
  type?: "button" | "submit" | "reset"
  disabled?: boolean
}
const props = withDefaults(defineProps<Props>(), { variant: "default", size: "default", type: "button", disabled: false })
</script>

<template>
  <button :type="props.type" :disabled="props.disabled" :class="cn(variants({ variant: props.variant, size: props.size }))">
    <slot />
  </button>
</template>
