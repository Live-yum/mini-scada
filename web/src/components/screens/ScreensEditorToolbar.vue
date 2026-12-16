<script setup lang="ts">
// Editor top bar: opened screen drafts and the save/publish actions. The page
// owns the draft state; this component only renders it and emits intents.
import AppearancePicker from '../AppearancePicker.vue'
import {inject,type ShallowRef} from 'vue'
const canvasTabs=inject<ShallowRef<HTMLElement|null>|null>('canvasTabs',null)
import type { EditorDoc, Screen } from '../../features/screens/types'

defineProps<{ openDocs: EditorDoc[]; activeDocId: string; draftAvailable?: boolean; selected: Screen | null; busy: boolean; versionStale: boolean; hasUnsavedChanges: boolean; autoSave: boolean; jsonOpen: boolean; activeDraftDirty: boolean }>()
const emit = defineEmits<{
  'switch-doc': [id: string]
  'close-doc': [id: string]
  'show-published': []
  'show-draft': []
  save: []
  publish: []
  'check-publish': [opener: HTMLElement]
  unpublish: []
  'open-advanced': []
  'open-versions': []
  'toggle-json': []
  'update:autoSave': [value: boolean]
  import: []
}>()
const switchDoc = (id: string) => emit('switch-doc', id)
const closeDoc = (id: string) => emit('close-doc', id)
const showPublished = () => emit('show-published')
const save = () => emit('save')
const publish = () => emit('publish')
const unpublish = () => emit('unpublish')
const openAdvanced = () => emit('open-advanced')
const importFile = () => emit('import')
</script>
<template>
 <header class="toolbar scada-editor-bar">
  <router-link class="editor-back" :aria-disabled="busy || undefined" to="/screens" title="返回画面管理" aria-label="返回画面管理"><svg viewBox="0 0 32 32" aria-hidden="true"><path d="M4 27V11L16 4l12 7v14l-5 3V14l-7 4-7-4v10zM10 11l6-3 6 3-6 3z" fill="var(--ui-shine)"/></svg><span class="visually-hidden">返回画面管理</span></router-link>
  <strong class="editor-label">可视化应用开发</strong>
  <Teleport :to="canvasTabs || 'body'" :disabled="!canvasTabs">
  <div class="editor-doc-tabs" :class="{docked:!!canvasTabs}" role="tablist" aria-label="已打开画面">
   <div v-for="doc in openDocs" :key="doc.id" class="editor-doc-tab" :class="{active:doc.id===activeDocId}">
    <button type="button" role="tab" :disabled="busy" :aria-selected="doc.id===activeDocId" :title="doc.name+((doc.id===activeDocId ? activeDraftDirty : doc.dirty)?'（未保存）':'')" @click="switchDoc(doc.id)">{{doc.name}}<template v-if="(doc.id===activeDocId ? activeDraftDirty : doc.dirty)"> •</template></button>
    <button type="button" class="doc-close" :disabled="busy" :aria-label="'关闭 '+doc.name" @click="closeDoc(doc.id)">×</button>
   </div>
  </div>
  </Teleport>
  <span v-if="!openDocs.length && selected" class="editor-loading" :title="selected.name">{{selected.name}}</span>
  <span class="editor-state" role="status" :title="selected ? '版本 v'+selected.version : undefined">
   <template v-if="!selected">{{busy?'加载画面…':'未加载画面'}}</template>
   <template v-else>
    <span>{{hasUnsavedChanges?'未保存':selected.draftVersionId?'有草稿':'无草稿'}}</span>
    <span v-if="selected.publishedVersionId"> · 有已发布快照</span>
    <span v-if="versionStale"> · 版本已变化</span>
    <span v-if="busy"> · 处理中…</span>
   </template>
  </span>
  <button class="doc-menu-button" type="button" :disabled="!openDocs.length || busy" popovertarget="doc-menu" aria-label="切换已打开画面" title="切换已打开画面">⌄</button>
  <div id="doc-menu" popover="auto" @click="($event.currentTarget as HTMLElement).hidePopover()">
   <button v-for="doc in openDocs" :key="doc.id" :aria-pressed="doc.id===activeDocId" :disabled="busy" @click="switchDoc(doc.id)">{{doc.name}}{{(doc.id===activeDocId?activeDraftDirty:doc.dirty)?' •':''}}</button>
  </div>
  <div class="editor-actions">
  <button type="button" class="primary editor-save" :disabled="busy||versionStale||!selected" @click="save" title="保存草稿" aria-label="保存草稿"><svg aria-hidden="true" viewBox="0 0 24 24"><path d="M4 3h13l4 4v14H4zM8 3v6h8V3M8 21v-8h9v8"/></svg><span>保存草稿</span></button>
  <div class="editor-action-strip">
  <AppearancePicker position="editor" />
  <button class="outline" :disabled="busy||!selected" title="从 MGP、JSON 或 ZIP 文件新建图纸" @click="importFile" aria-label="导入"><svg aria-hidden="true" viewBox="0 0 24 24"><path d="M4 14v5h16v-5M12 3v12m-5-5 5 5 5-5"/></svg><span class="visually-hidden">导入</span></button>
  <button class="outline" :disabled="busy||!draftAvailable" @click="emit('show-draft')" title="预览草稿" aria-label="预览草稿"><svg aria-hidden="true" viewBox="0 0 24 24"><path d="M5 4v16l15-8z"/></svg><span class="visually-hidden">预览草稿</span></button>
  <button class="outline" :disabled="busy||!selected||versionStale||!selected.publishedVersionId" :title="selected&&!selected.publishedVersionId?'当前画面没有已发布版本，请先发布草稿':'预览发布快照'" @click="showPublished" aria-label="预览发布快照"><svg aria-hidden="true" viewBox="0 0 24 24"><path d="M2 4h20v14H2zM9 21h6m-3-3v3M10 8l5 3-5 3z"/></svg><span class="visually-hidden">预览发布快照</span></button>
  <label class="editor-auto-save"><input type="checkbox" :checked="autoSave" @change="emit('update:autoSave',($event.target as HTMLInputElement).checked)">自动保存草稿</label>
  <button class="outline" :disabled="busy||!selected" :aria-expanded="jsonOpen" @click="emit('toggle-json')" title="高级 JSON" aria-label="高级 JSON"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M8 4H6v6l-3 2 3 2v6h2M16 4h2v6l3 2-3 2v6h-2"/></svg><span class="visually-hidden">高级 JSON</span></button>
  <button type="button" class="outline" :disabled="busy||!selected" title="版本记录" aria-label="版本记录" aria-haspopup="dialog" @click="emit('open-versions')"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 11a9 9 0 1 1 3 7M3 5v6h6m3-4v5l4 2"/></svg><span class="visually-hidden">版本记录</span></button>
  <button class="outline publish-check-button" aria-label="发布检查" title="发布检查（不发布）" :disabled="busy||versionStale||hasUnsavedChanges||!selected?.draftVersionId" @click="emit('check-publish',$event.currentTarget as HTMLElement)">
   <svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" aria-hidden="true"><rect x="3" y="2.5" width="10" height="11" rx="1.5"/><path d="m5.5 8 1.8 1.8 3.2-3.5"/></svg>
  </button>
  <button class="outline" :disabled="busy||versionStale||hasUnsavedChanges||!selected||!selected.draftVersionId" @click="publish" title="发布草稿" aria-label="发布草稿"><svg aria-hidden="true" viewBox="0 0 24 24"><path d="M4 15v5h16v-5M12 16V3m-5 5 5-5 5 5"/></svg><span class="visually-hidden">发布草稿</span></button>
  <button class="outline" :disabled="busy||versionStale||!selected||!selected.publishedVersionId" @click="unpublish" title="取消发布" aria-label="取消发布"><svg aria-hidden="true" viewBox="0 0 24 24"><path d="M5 5l14 14M4 12a8 8 0 1 0 8-8 8 8 0 0 0-8 8"/></svg><span class="visually-hidden">取消发布</span></button>
  <button class="outline" :disabled="busy||!selected" @click="openAdvanced" title="画面配置" aria-label="画面配置"><svg aria-hidden="true" viewBox="0 0 24 24"><path d="M9 14l6-6M7 9 4 12a5 5 0 0 0 7 7l3-3m-4-8 3-3a5 5 0 0 1 7 7l-3 3"/></svg><span class="visually-hidden">画面配置</span></button>
  </div>
  </div>
 </header>
</template>
<style scoped>
.scada-editor-bar{flex:none;display:flex;align-items:center;gap:var(--ui-space-2);min-height:52px;padding:4px 16px;color:var(--ui-chrome);flex-wrap:wrap;border:0;border-radius:0;min-width:0}
.editor-back{display:grid;place-items:center;width:28px;height:28px;flex:none;text-decoration:none;border-radius:var(--radius)}
.editor-back svg{width:28px;height:28px}
.editor-back:hover{background:var(--ui-nav-hover)}
.editor-label{font-size:16px;font-weight:400;white-space:nowrap}
.editor-loading,.editor-state{font-size:12px;color:var(--ui-chrome-sub);min-width:0}
.editor-loading{overflow:hidden;text-overflow:ellipsis;white-space:nowrap;max-inline-size:16ch}
.editor-state{display:block}
.editor-state span{white-space:nowrap}
.editor-actions,.editor-action-strip{display:flex;align-items:center;gap:var(--ui-space-1);min-width:0}
.editor-actions{margin-inline-start:auto;max-inline-size:100%}
/* Contain the absolutely positioned accessible names inside the scroller;
   otherwise their static positions can extend the page past the strip. */
.editor-action-strip{position:relative;overflow-x:auto;overscroll-behavior-inline:contain}
.editor-actions button.outline{inline-size:32px;block-size:32px;flex:none;display:grid;place-items:center;padding:0;color:var(--ui-chrome);border:0;background:transparent}
.editor-actions button svg{width:18px;height:18px;stroke:currentColor;stroke-width:1.65;fill:none;stroke-linejoin:round;stroke-linecap:round}
.editor-actions button:hover:not(:disabled){background:var(--ui-glaze)}
.editor-actions .editor-save{display:inline-flex;align-items:center;justify-content:center;gap:var(--ui-space-1);block-size:32px;flex:none;padding:0 8px;color:var(--ui-on-accent);background:var(--c-primary);font-weight:650;white-space:nowrap}
.editor-actions .editor-save:hover:not(:disabled){background:var(--c-primary-hover)}
.editor-actions .editor-save:focus-visible{outline-color:var(--ui-focus-on-accent)}
.editor-actions .editor-save:disabled{color:var(--ui-chrome-sub);background:var(--ui-glaze)}
.editor-actions :is(button,input):focus-visible{outline-offset:-3px}
.editor-action-strip>*{flex:none}
.editor-auto-save{font-size:12px;white-space:nowrap;display:flex;align-items:center;gap:var(--ui-space-1)}
.editor-action-strip .editor-auto-save input:focus-visible{outline-color:var(--ui-focus-on-chrome)}
.editor-doc-tabs{display:flex;align-items:center;gap:4px;max-width:40vw;overflow:auto;padding:2px;min-width:0}
.editor-doc-tab{display:flex;align-items:center;gap:2px;border:1px solid var(--ui-chrome-line);border-radius:var(--radius);background:var(--c-nav);white-space:nowrap}
.editor-doc-tab.active{border-color:var(--c-primary);background:var(--c-primary-soft)}
.editor-doc-tab > button[role=tab]{border:0;background:transparent;padding:3px 7px;color:var(--ui-chrome-sub);font-size:12px;white-space:nowrap}
.editor-doc-tab.active > button[role=tab]{color:var(--c-primary-active);font-weight:600}
.editor-doc-tab .doc-close{border:0;background:transparent;color:var(--ui-chrome-sub);padding:0 5px;font-size:13px;line-height:1}
.editor-doc-tab.active .doc-close{color:var(--c-text-2)}
.editor-doc-tab .doc-close:hover:not(:disabled){color:var(--c-bad);background:var(--c-bad-soft)}
.editor-doc-tab .doc-close:focus-visible{outline:2px solid currentColor;outline-offset:-2px}
@media(max-width:850px){
 .editor-label{display:none}
 .scada-editor-bar{padding-inline:var(--ui-space-2)}
}
@media(max-width:740px){
 .scada-editor-bar{gap:var(--ui-space-1);padding-block:var(--ui-space-1)}
 .editor-actions{display:grid;grid-template-columns:max-content minmax(0,1fr);inline-size:100%;margin:0;gap:var(--ui-space-2)}
 .editor-doc-tabs:not(.docked){max-width:65vw}
}
.editor-doc-tabs.docked{height:32px;max-width:100%;padding:0;gap:0;scrollbar-width:thin}
.docked .editor-doc-tab{height:100%;border:0;border-radius:0;background:var(--c-panel-2)}
.docked .editor-doc-tab button[role=tab]{color:var(--c-text);max-width:210px;overflow:hidden;text-overflow:ellipsis}
.docked .editor-doc-tab.active{background:var(--c-primary)}
.docked .editor-doc-tab:not(.active) .doc-close{color:var(--c-text-2)}
.docked .editor-doc-tab.active button{color:var(--ui-on-accent)}
.docked .editor-doc-tab .doc-close:hover:not(:disabled){color:var(--c-bad)}
#doc-menu{inset:50px 12px auto auto;margin:0;border:1px solid var(--c-line);padding:4px;max-height:60vh;max-width:70vw}
#doc-menu button{display:block;text-align:left;width:100%;padding:7px 12px;background:var(--c-panel);border:0}
#doc-menu button:hover,#doc-menu button[aria-pressed=true]{background:var(--c-primary-soft);color:var(--c-primary-active)}
.doc-menu-button{margin-inline-start:auto;flex:none;min-height:28px;min-width:28px;background:transparent;color:var(--ui-chrome);border:0}
</style>
