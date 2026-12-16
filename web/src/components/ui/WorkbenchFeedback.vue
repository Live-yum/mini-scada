<script setup lang="ts">
defineProps<{state:'loading'|'empty'|'offline'|'error';title:string;detail?:string;action?:string;busy?:boolean;label?:string;heading?:'h1'|'h2'|'h3'}>()
const emit=defineEmits<{action:[]}>()
</script>

<template>
 <section class="workbench-feedback" :data-state="state" :aria-busy="busy||undefined" :aria-label="label||title">
  <div v-if="state==='loading'" class="feedback-skeleton" aria-hidden="true">
   <span v-for="line in 3" :key="line"></span>
  </div>
  <svg v-else aria-hidden="true" class="feedback-icon" viewBox="0 0 24 24" width="24" height="24" fill="none" stroke="currentColor" stroke-width="1.7">
   <path v-if="state==='offline'" d="M3 12h6m6 0h6M9 4v4m6-4v4M8 13v2a4 4 0 0 0 4 4v2m4-8v2M4 4l16 16" />
   <path v-else-if="state==='error'" d="M11.1 4.5 3.4 18a1 1 0 0 0 .9 1.5h15.4a1 1 0 0 0 .9-1.5L12.9 4.5a1 1 0 0 0-1.8 0zM12 9v4m0 2.5v1" />
   <path v-else d="M4 5h16l2 6v7a1 1 0 0 1-1 1H3a1 1 0 0 1-1-1v-7l2-6zm-2 7h6l2 2h4l2-2h6" />
  </svg>
  <div class="feedback-copy">
   <component :is="heading||'p'" class="feedback-title" :role="state==='loading'?'status':undefined">{{ title }}</component>
   <p v-if="detail" class="feedback-detail" :role="state==='error'?'alert':undefined">{{ detail }}</p>
  </div>
  <button v-if="action" type="button" class="outline" :disabled="busy" @click="emit('action')">{{ action }}</button>
 </section>
</template>

<style scoped>
.workbench-feedback{display:grid;min-inline-size:0;justify-items:start;align-content:center;gap:10px;padding:16px;background:var(--c-panel);border:1px solid var(--c-line);border-radius:var(--radius);color:var(--c-text);overflow-wrap:anywhere}
.feedback-copy{min-inline-size:0}
.feedback-title{margin:0;font-weight:650}
h1.feedback-title{font-size:18px;line-height:1.4}
.feedback-detail{margin:4px 0 0;color:var(--c-text-2)}
.feedback-icon{color:var(--c-text-2)}
[data-state=error] .feedback-icon{color:var(--status-invalid-ink)}
[data-state=offline] .feedback-icon{color:var(--status-unavailable-ink)}
.feedback-skeleton{display:grid;gap:6px;inline-size:min(100%,18rem)}
.feedback-skeleton span{block-size:7px;border-radius:2px;background:var(--c-fill)}
.feedback-skeleton span:nth-child(2){inline-size:76%}
.feedback-skeleton span:nth-child(3){inline-size:54%}
</style>
