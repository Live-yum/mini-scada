<script setup lang="ts">
import { onMounted, ref } from 'vue'
import ScenePreview from '../../shared/scene/renderer/ScenePreview.vue'
import { zoomStep } from '../../shared/scene/model/sceneViewport'

const props = defineProps<{
  mode: 'draft' | 'published'
  title: string
  id: string
  slug: string
  draftVersion: string
  publishedVersion: string
  draft: unknown
  published: unknown
  busy: boolean
  error: string
  dirty: boolean
}>()
const emit = defineEmits<{ close: []; draft: []; published: [] }>()
const dialog = ref<HTMLDialogElement | null>(null), zoom = ref(1)
onMounted(() => dialog.value?.showModal())
function close() { dialog.value?.close() }
function change(next: 'draft' | 'published') {
  if (next === props.mode) return
  zoom.value = 1
  if (next === 'draft') emit('draft')
  else emit('published')
}
</script>

<template>
 <dialog ref="dialog" class="screen-preview-dialog" aria-label="画面预览" @close="emit('close')">
  <header class="preview-head"><div><strong>{{title}}</strong><span class="preview-tag" title="不执行实时绑定或交互动作">静态预览</span></div><button type="button" class="preview-close" autofocus aria-label="关闭画面预览" title="关闭画面预览" @click="close">×</button></header>
  <div class="preview-tools">
   <div class="preview-segment" role="group" aria-label="预览版本">
    <button type="button" class="outline" :aria-pressed="mode==='draft'" :disabled="!draft||busy" @click="change('draft')">当前草稿</button>
    <button type="button" class="outline" :aria-pressed="mode==='published'" :disabled="!publishedVersion||busy" @click="change('published')">已发布</button>
   </div>
   <span class="preview-tag" data-preview-source>
    {{mode==='published'?'来源：已发布快照':dirty?'来源：编辑器内存 · 包含未保存修改':draftVersion?'来源：已保存草稿':'来源：尚未保存的初始草稿'}}
    <abbr v-if="mode==='published'?publishedVersion:(!dirty&&draftVersion)" :title="mode==='published'?publishedVersion:draftVersion"> · 版本 {{(mode==='published'?publishedVersion:draftVersion).slice(0,8)}}</abbr>
    · 无实时数据
   </span>
   <a v-if="publishedVersion && slug" class="text-button" :href="'/view/'+encodeURIComponent(slug)" target="_blank" rel="noopener noreferrer">独立运行已发布版本 ↗</a>
   <div class="preview-zoom" role="group" aria-label="预览缩放">
    <button type="button" class="outline" aria-label="缩小预览" :disabled="zoom<=0.25" @click="zoom=zoomStep(zoom,-1)">−</button>
    <span>{{Math.round(zoom*100)}}%</span>
    <button type="button" class="outline" aria-label="放大预览" :disabled="zoom>=4" @click="zoom=zoomStep(zoom,1)">＋</button>
    <button type="button" class="outline" @click="zoom=1">适配</button>
   </div>
  </div>
  <div class="preview-content">
   <ScenePreview v-if="mode==='draft'&&draft" key="draft" :scene="draft" :asset-scope="{kind:'draft',key:id,version:draftVersion}" :zoom="zoom" compact />
   <ScenePreview v-else-if="mode==='published'&&published" key="published" :scene="published" :asset-scope="{kind:'runtime',key:slug,version:publishedVersion}" :zoom="zoom" compact />
   <p v-else-if="busy" role="status">读取发布快照…</p>
   <p v-else-if="error" class="alert error" role="alert">{{error}}</p>
  </div>
 </dialog>
</template>

<style scoped>
.screen-preview-dialog{width:min(1120px,calc(100vw - 32px));max-height:calc(100dvh - 32px);padding:0;border:1px solid var(--c-line);border-radius:8px;background:var(--c-panel);color:var(--c-text);box-shadow:var(--shadow)}
.screen-preview-dialog::backdrop{background:var(--ui-backdrop)}
.preview-head,.preview-tools,.preview-segment,.preview-zoom{display:flex;align-items:center;gap:6px;flex-wrap:wrap}
.preview-head{justify-content:space-between;background:var(--c-top-2,var(--c-nav));color:var(--ui-chrome);padding:9px 13px}
.preview-tag{font-size:12px;padding:0 7px;opacity:.82}
.preview-tools{border-bottom:1px solid var(--c-line);padding:8px 12px}
.preview-zoom{margin-left:auto}
.preview-zoom span{min-width:42px;text-align:center;font-size:12px;font-variant-numeric:tabular-nums}
.preview-segment button[aria-pressed=true]{background:var(--c-primary-soft);border-color:var(--c-primary);color:var(--c-primary-active)}
.preview-content{padding:12px}
.preview-head{background:var(--c-panel);color:var(--c-text);padding:12px 18px;border-bottom:1px solid var(--c-line);font-size:15px}
.preview-head .preview-tag{margin-left:10px;background:var(--c-primary-soft);color:var(--c-primary-active);border-radius:4px;padding:3px 7px;opacity:1}
.preview-close{width:30px;height:30px;border:none;background:transparent;color:var(--c-muted);font-size:21px;line-height:1;border-radius:5px}
.preview-close:hover{background:var(--c-panel-2)}
.preview-tools{padding:10px 16px;gap:10px}
.preview-tools a{text-decoration:none}
.preview-tools abbr{text-decoration:none;font-variant-numeric:tabular-nums}
.preview-segment,.preview-zoom{background:var(--c-panel-2);border-radius:7px;gap:2px;padding:3px}
.preview-segment button,.preview-zoom button{background:transparent;border:1px solid transparent;border-radius:5px;padding:4px 10px}
.preview-segment button[aria-pressed=true],.preview-zoom button:hover{background:var(--c-panel);box-shadow:0 1px 3px var(--ui-ring);color:var(--c-primary);border-color:var(--c-line)}
.preview-content{background:var(--c-panel-2)}
</style>
