<script setup lang="ts">
defineProps<{label:string;bound:boolean;disabled:boolean}>()
</script>
<template>
 <button type="button" class="bind-link" :disabled="disabled" :class="{bound}" :aria-label="'绑定'+label" :title="(bound?'编辑绑定 · ':'绑定 · ')+label" :aria-pressed="bound">
  <svg viewBox="0 0 24 24" width="16" height="16" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round">
   <path d="M10 13a4.5 4.5 0 0 0 6.4 0l4-4a4.5 4.5 0 0 0-6.4-6.4L11.7 5M14 11a4.5 4.5 0 0 0-6.4 0l-4 4A4.5 4.5 0 0 0 10 21.4l2.3-2.4"/>
  </svg>
 </button>
</template>
<style scoped>
button.bind-link{display:inline-grid;place-items:center;border:0;padding:0;width:24px;min-width:24px;height:26px;min-height:0;flex:none;border-radius:4px;background:transparent;color:var(--c-text-2);cursor:pointer}
button.bind-link:hover,button.bind-link.bound{background:var(--c-primary-soft);color:var(--c-primary)}
button.bind-link:disabled{opacity:.45;cursor:default}
</style>
