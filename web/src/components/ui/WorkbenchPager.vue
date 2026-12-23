<script setup lang="ts">
defineProps<{
  label: string
  suffix?: string
  disabled?: boolean
  hasPrev: boolean
  hasNext: boolean
}>()
const emit = defineEmits<{ change: [direction: -1 | 1] }>()
</script>

<template>
  <div class="pager workbench-pager" role="group" :aria-label="label">
    <slot />
    <button type="button" class="outline" :disabled="disabled || !hasPrev" @click="emit('change', -1)">上一页{{ suffix }}</button>
    <button type="button" class="outline" :disabled="disabled || !hasNext" @click="emit('change', 1)">下一页{{ suffix }}</button>
  </div>
</template>
