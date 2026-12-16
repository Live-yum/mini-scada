<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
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
const source = computed(() => props.mode === 'published' ? '已发布快照' : props.dirty ? '编辑器内存（含未保存修改）' : props.draftVersion ? '已保存草稿' : '尚未保存的初始草稿')
const sourceVersion = computed(() => props.mode === 'published' ? props.publishedVersion : props.dirty ? '' : props.draftVersion)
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
   <div class="preview-context">
    <dl class="preview-facts" data-preview-source>
     <div><dt>来源</dt><dd>{{ source }}</dd></div>
     <div v-if="sourceVersion"><dt>版本</dt><dd><abbr :title="sourceVersion">{{ sourceVersion.slice(0,8) }}</abbr></dd></div>
     <div class="preview-static"><dt class="visually-hidden">数据模式</dt><dd>无实时数据</dd></div>
    </dl>
    <a v-if="publishedVersion && slug" class="link-button preview-live" :href="'/view/'+encodeURIComponent(slug)" target="_blank" rel="noopener noreferrer">独立运行已发布版本 <span aria-hidden="true">↗</span></a>
   </div>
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
.screen-preview-dialog{container:editor-preview / inline-size;width:min(1120px,calc(100vw - 32px));max-height:calc(100dvh - 32px);padding:0;border:1px solid var(--c-line);border-radius:var(--radius-lg);background:var(--c-panel);color:var(--c-text);box-shadow:var(--shadow)}
.screen-preview-dialog::backdrop{background:var(--ui-backdrop)}
.preview-head,.preview-segment,.preview-zoom{display:flex;align-items:center;gap:6px;flex-wrap:wrap}
.preview-head{justify-content:space-between;background:var(--c-panel);color:var(--c-text);padding:12px 18px;border-bottom:1px solid var(--c-line);font-size:15px}
.preview-head .preview-tag{display:inline-block;margin-inline-start:10px;background:var(--c-primary-soft);color:var(--c-primary-active);border-radius:var(--radius);padding:2px 7px;font-size:12px}
.preview-close{width:32px;height:32px;border:1px solid transparent;background:transparent;color:var(--c-muted);font-size:21px;line-height:1;border-radius:var(--radius)}
.preview-close:hover{background:var(--c-panel-2);border-color:var(--c-line)}
.preview-tools{display:grid;grid-template-columns:max-content minmax(0,1fr) max-content;grid-template-areas:"segment context zoom";align-items:center;gap:8px 12px;border-bottom:1px solid var(--c-line);padding:10px 14px}
.preview-segment{grid-area:segment}
.preview-zoom{grid-area:zoom;justify-self:end}
.preview-context{grid-area:context;display:flex;align-items:center;flex-wrap:wrap;gap:6px 12px;min-width:0;padding-inline-start:12px;border-inline-start:1px solid var(--c-line)}
.preview-facts{display:flex;align-items:center;flex-wrap:wrap;min-width:0;gap:3px 10px;margin:0;font-size:12px;color:var(--c-text-2)}
.preview-facts > div{display:flex;align-items:baseline;gap:4px;min-width:0}
.preview-facts dt{color:var(--c-muted);white-space:nowrap}
.preview-facts dd{margin:0;overflow-wrap:anywhere}
.preview-facts abbr{display:inline-block;padding:1px 5px;background:var(--c-panel-2);color:var(--c-text-2);border-radius:var(--radius);text-decoration:none;font-family:ui-monospace,monospace;font-variant-numeric:tabular-nums}
.preview-static dd{padding:1px 6px;border:1px solid var(--c-line);border-radius:var(--radius);white-space:nowrap;background:var(--c-panel-2);color:var(--c-text-2)}
.preview-live{width:max-content;max-width:100%;min-height:30px;gap:6px;padding:3px 8px;color:var(--c-primary);font-size:12px}
.preview-live span{flex:none}
.preview-zoom span{min-width:40px;text-align:center;font-size:12px;font-variant-numeric:tabular-nums}
.preview-segment,.preview-zoom{background:var(--c-panel-2);border:1px solid var(--c-line);border-radius:var(--radius);gap:2px;padding:3px}
.preview-segment button,.preview-zoom button{background:transparent;border:1px solid transparent;border-radius:var(--radius);min-height:30px;padding:3px 7px;white-space:nowrap}
.preview-segment button[aria-pressed=true],.preview-zoom button:hover:not(:disabled){background:var(--c-panel);color:var(--c-primary-active);border-color:var(--c-line)}
.preview-content{padding:12px;background:var(--c-panel-2)}
@container editor-preview (max-width: 800px){
 .preview-tools{grid-template-columns:minmax(0,1fr) max-content;grid-template-areas:"segment zoom" "context context"}
 .preview-segment{justify-self:start}
 .preview-context{padding:8px 0 0;border-inline-start:0;border-top:1px solid var(--c-line)}
}
@container editor-preview (max-width: 370px){
 .preview-tools{grid-template-columns:minmax(0,1fr);grid-template-areas:"segment" "context" "zoom";padding:9px 12px}
 .preview-zoom{justify-self:start}
 .preview-head{padding:9px 12px}
}
</style>
