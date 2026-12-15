<script setup lang="ts">
defineProps<{ usable: boolean; placeholderCount: number }>()
</script>

<template>
  <div v-if="!usable || placeholderCount" class="editor-alerts" role="status">
    <span v-if="!usable">无法编辑画布：检查尺寸或图层可见性。</span>
    <span v-else title="详见诊断">{{placeholderCount}} 个占位图元</span>
  </div>
</template>

<style scoped>
.editor-alerts{flex:none;padding:4px 10px;color:var(--c-warn);background:var(--c-warn-soft);border-bottom:1px solid var(--c-line);font-size:12px}
</style>
