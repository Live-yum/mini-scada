<script setup lang="ts">
// Version history, publish/unpublish and version re-import for the selected
// screen (or a screen picker when nothing is selected yet).
import { computed, inject, ref, watch } from 'vue'
import { screensContextKey } from '../../features/screens/screensContext'
import type { RestoredVersion, Screen } from '../../features/screens/types'
import ScreensShareDialog from './ScreensShareDialog.vue'
import { thumbURL } from '../../features/screens/screensList'
import ScreenVersions from '../../features/screens/components/ScreenVersions.vue'
import SceneVersionCompare from '../../features/screens/components/SceneVersionCompare.vue'

const props=defineProps<{ selected: Screen | null; versionStale: boolean; hasUnsavedChanges: boolean; addressed?:boolean; reading?:boolean; loadError?:string }>()
const emit = defineEmits<{
  publish: [note:string]
  unpublish: []
  'show-published': []
  restored: [result: RestoredVersion]
  'restore-uncertain': [id: string]
  'busy-change': [busy: boolean]
  retry: []
}>()
const host = inject(screensContextKey)!
const screens = host.screens
const busy = host.busy
const publishNote=ref('')
const failedPreview=ref('')
const previewURL=computed(()=>props.selected ? thumbURL(props.selected) : '')
const sharing=ref(false)
watch(()=>[props.selected?.id,props.selected?.publishedVersionId],()=>{publishNote.value='';sharing.value=false})
const publish = () => emit('publish',publishNote.value)
const unpublish = () => emit('unpublish')
const showPublished = () => emit('show-published')
const onVersionRestored = (result: RestoredVersion) => emit('restored', result)
const onRestoreUncertain = (id: string) => emit('restore-uncertain', id)
const onVersionBusy = (value: boolean) => emit('busy-change', value)
</script>
<template>
 <div v-if="selected" class="release-page">
  <header class="release-header">
   <h2 :title="selected.name">版本与发布：{{selected.name}}</h2>
   <router-link to="/screens">← 返回画面管理</router-link>
  </header>
  <article class="panel drawing-card">
    <div class="drawing-preview">
     <img v-if="(selected.draftVersionId || selected.publishedVersionId) && failedPreview!==previewURL" :key="previewURL" :src="previewURL" :alt="selected.name+' 缩略图'" @error="failedPreview=previewURL">
     <button v-else-if="failedPreview" class="text-button" @click="failedPreview=''">重试预览</button>
     <span v-else>暂无预览</span>
     <small v-if="selected.draftVersionId && selected.draftVersionId!==selected.publishedVersionId">草稿</small>
    </div>
    <div class="drawing-summary">
    <header><strong :title="selected.name">{{selected.name}}</strong>
     <span class="tag" :class="{good:selected.publishedVersionId}">{{selected.publishedVersionId?'已发布':'未发布'}}</span>
    </header>
    <div class="drawing-actions">
     <a v-if="selected.publishedVersionId" :href="'/view/'+encodeURIComponent(selected.slug)" target="_blank" rel="noopener" title="查看已发布画面">
      <svg viewBox="0 0 24 24"><rect x="2" y="4" width="20" height="13" rx="2"/><path d="M12 17v4M8 21h8"/></svg>查看</a>
     <router-link :to="'/screens/'+selected.id+'/edit'" title="开发">
      <svg viewBox="0 0 24 24"><path d="M14 5l5 5M4 20l5-1L22 6l-5-5L4 14zM3 3h7M3 3v7"/></svg>开发</router-link>
     <button type="button" aria-haspopup="dialog" @click="sharing=true">
      <svg viewBox="0 0 24 24"><rect x="5" y="10" width="14" height="11" rx="2"/><path d="M8 10V6a4 4 0 0 1 8 0M12 14v3"/></svg>免登录访问</button>
    </div>
    </div>
  </article>
  <ScreensShareDialog v-if="sharing" :screen="selected" :blocked="busy||versionStale" @dismiss="sharing=false" />
  <section class="panel publishing-panel">
   <div class="publish-row">
    <h3>发布管理</h3>
    <input v-model="publishNote" :disabled="busy" placeholder="发布备注（选填）" aria-label="发布备注" maxlength="200">
    <button class="primary" :disabled="busy||versionStale||hasUnsavedChanges||!selected.draftVersionId" @click="publish">发布草稿</button>
    <button class="outline" :disabled="busy||versionStale||!selected.publishedVersionId" @click="unpublish">取消发布</button>
    <button class="outline" :disabled="busy||!selected.publishedVersionId" @click="showPublished">查看发布快照</button>
   </div>
  <p v-if="versionStale" class="alert warning">画面版本状态需要核对；请在画面列表重新选择画面。</p>
  <p v-if="hasUnsavedChanges" class="alert warning">当前修改尚未保存；保存后才能发布。</p>
  <SceneVersionCompare v-if="!versionStale" :key="selected.id + '-comparison'" :screen-id="selected.id" :expected-version="selected.version" :draft-id="selected.draftVersionId" :published-id="selected.publishedVersionId" :unsaved="hasUnsavedChanges" />
  <ScreenVersions :key="selected.id" :screen-id="selected.id" :expected-version="selected.version" :can-restore="!busy && !versionStale && !hasUnsavedChanges" @restored="onVersionRestored" @restore-uncertain="onRestoreUncertain" @busy-change="onVersionBusy" />
  <div class="version-upload">
   <h3>回导版本 ZIP</h3>
   <p class="sub">在导入任务中选择版本包，核对后再提交为草稿。不会自动改变已发布画面。</p>
   <router-link class="outline link-button" :to="{path:'/imports',query:{versionOf:selected.id}}">前往回导版本 ZIP</router-link>
  </div>
  </section>
 </div>
 <section v-else-if="addressed" class="panel">
  <h2>版本与发布</h2>
  <p v-if="busy||reading" role="status">正在读取指定画面…</p>
  <template v-else>
   <p v-if="!loadError" class="sub">没有可操作的指定画面。</p>
   <button type="button" class="outline" @click="emit('retry')">重新读取指定画面</button>
   <router-link class="link-button" to="/screens">返回画面管理</router-link>
  </template>
 </section>
 <section v-else class="panel">
  <h2>选择画面</h2>
  <div class="cards">
   <article v-for="s in screens" :key="s.id" class="card">
    <div class="card-body"><strong>{{s.name}}</strong><span class="sub">{{s.slug}} · v{{s.version}} · {{s.publishedVersionId?'已发布':'未发布'}}</span></div>
    <div class="card-actions"><router-link class="text-button" :to="'/screens/'+encodeURIComponent(s.id)+'/versions'">查看版本</router-link></div>
   </article>
  </div>
  <p v-if="!screens.length" class="empty" :role="busy||reading?'status':undefined">{{busy||reading?'正在读取…':loadError?'未能读取画面列表':'暂无画面'}}</p>
  <button v-if="loadError&&!reading" type="button" class="outline" @click="emit('retry')">重新读取画面列表</button>
 </section>
</template>
<style scoped>
.release-page{display:grid;gap:16px;min-width:0;grid-template-columns:minmax(0,1fr);container-type:inline-size}
.release-header,.drawing-card header,.drawing-actions,.publish-row{display:flex;align-items:center;gap:12px}
.release-header,.drawing-card header{justify-content:space-between}
.release-header h2,.drawing-card strong{margin:0;white-space:nowrap;text-overflow:ellipsis;overflow:hidden}
.release-header h2{font-size:18px}
.release-header a{white-space:nowrap;color:var(--c-primary);text-decoration:none}
.drawing-card{display:grid;grid-template-columns:minmax(120px, min(28%, 275px)) minmax(0,1fr);align-items:center;overflow:hidden;padding:12px;gap:16px;min-width:0}
.drawing-summary{min-width:0;display:grid;gap:8px;justify-items:start}
.drawing-card header{justify-content:start;max-width:100%;font-size:15px}
.drawing-card .tag{flex-shrink:0}
.drawing-preview{position:relative;display:grid;place-items:center;aspect-ratio:16/9;background:var(--c-panel-2);color:var(--c-muted)}
.drawing-preview img{position:absolute;width:100%;height:100%;object-fit:contain}
.drawing-preview small{position:absolute;bottom:6px;left:6px;background:var(--ui-backdrop);color:var(--ui-chrome);padding:2px 7px;border-radius:4px}
.drawing-actions{justify-content:start;gap:4px;flex-wrap:wrap;max-width:100%}
.drawing-actions :is(a,button){display:inline-flex;align-items:center;gap:5px;border:0;background:none;color:var(--c-text);font-size:13px;text-decoration:none;padding:7px;cursor:pointer}
.drawing-actions :is(a,button):hover{color:var(--c-primary);background:var(--c-primary-soft)}
.drawing-actions svg{width:17px;height:17px;fill:none;stroke:currentColor;stroke-width:1.7;stroke-linejoin:round;stroke-linecap:round}
.publish-row{flex-wrap:wrap;gap:8px}
.publish-row h3{margin-right:auto;font-size:16px}
.publish-row input{width:clamp(160px,25%,360px)}
.publishing-panel{min-width:0}
.publishing-panel :deep(.version-comparison){display:flex;align-items:center;gap:12px;flex-wrap:wrap}
.publishing-panel :deep(.version-comparison :is(.panel-head,p)){margin:0}
.publishing-panel :deep(.version-comparison .table-wrap){width:100%}
@container(max-width:800px){.publish-row h3{width:100%}.publishing-panel{padding:12px}.release-header h2{font-size:15px}}
@container(max-width:440px){.drawing-card{grid-template-columns:minmax(0,1fr);gap:8px}.drawing-preview{width:100%;max-height:128px}}
</style>
