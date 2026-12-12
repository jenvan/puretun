<script setup lang="ts">
const model = defineModel<string | number>({ default: "" })
withDefaults(defineProps<{ type?: string; placeholder?: string; autocomplete?: string; required?: boolean; readonly?: boolean }>(), {
  type: "text",
  required: false,
  readonly: false,
})
</script>

<template>
  <input
    v-model="model"
    :type="type"
    :placeholder="placeholder"
    :autocomplete="autocomplete"
    :required="required"
    :readonly="readonly"
    class="h-9 w-full rounded-md border border-neutral-300 bg-white px-3 text-sm outline-none focus:border-neutral-500 focus:ring-2 focus:ring-neutral-200 dark:border-neutral-700 dark:bg-neutral-900 dark:focus:ring-neutral-700"
  />
</template>
