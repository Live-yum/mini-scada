<script setup lang="ts">
import Screens from './Screens.vue'
const props = defineProps<{ id: string }>()
</script>

<template>
  <div class="editor-route">
    <Screens section="editor" :screen-id="props.id" />
  </div>
</template>

<style scoped>
.editor-route { height: 100vh; display: flex; flex-direction: column; min-height: 0; overflow: hidden; padding: 0; background: var(--c-bg); }
.editor-route > :deep(.toolbar) { flex: none; }
.editor-route > :deep(.page-head) { display: none; }
</style>
