<script setup lang="ts">
defineProps<{ titleClass?: string }>()
</script>

<template>
  <header class="page-head workbench-header">
    <div :class="titleClass"><slot /></div>
    <div v-if="$slots.actions" class="page-head-actions"><slot name="actions" /></div>
  </header>
</template>
