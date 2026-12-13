<script setup lang="ts">
// Version history, publish/unpublish and version re-import for the selected
// screen (or a screen picker when nothing is selected yet).
import { computed, inject, ref, watch } from 'vue'
import { screensContextKey } from '../../features/screens/screensContext'
import type { RestoredVersion, Screen } from '../../features/screens/types'
import ScenePreview from '../../shared/scene/renderer/ScenePreview.vue'
import ScreenVersions from '../../features/screens/components/ScreenVersions.vue'
import SceneVersionCompare from '../../features/screens/components/SceneVersionCompare.vue'

const props=defineProps<{ selected: Screen | null; publishedPreview: unknown; versionStale: boolean; hasUnsavedChanges: boolean }>()
const emit = defineEmits<{
  publish: [note:string]
  unpublish: []
  'show-published': []
  restored: [result: RestoredVersion]
  'restore-uncertain': [id: string]
  'busy-change': [busy: boolean]
  choose: [screen: Screen]
}>()
const host = inject(screensContextKey)!
const screens = host.screens
const flow = host.flow
const busy = host.busy
const stageWriteBusy = computed(() => flow.stageWriteBusy)
const versionStageBusy = computed(() => flow.versionStageBusy)
const versionFile = computed(() => flow.versionFile)
const pickVersion = (event: Event) => flow.pickVersion(event)
const importVersionZip = () => flow.importVersionZip()
const publishNote=ref('')
watch(()=>[props.selected?.id,props.selected?.publishedVersionId],()=>{publishNote.value=''})
const publish = () => emit('publish',publishNote.value)
const unpublish = () => emit('unpublish')
const showPublished = () => emit('show-published')
const onVersionRestored = (result: RestoredVersion) => emit('restored', result)
const onRestoreUncertain = (id: string) => emit('restore-uncertain', id)
const onVersionBusy = (value: boolean) => emit('busy-change', value)
const choose = (screen: Screen) => emit('choose', screen)
</script>
<template>
 <section v-if="selected" class="panel publishing-panel">
  <div class="panel-head">
   <div><h2>版本与发布：{{selected.name}}</h2><p class="sub">草稿 {{selected.draftVersionId?'存在':'无'}} · 已发布 {{selected.publishedVersionId?'是':'否'}} · 当前版本 {{selected.version}}</p></div>
   <div class="panel-tools">
    <input v-model="publishNote" :disabled="busy" placeholder="发布备注（选填）" aria-label="发布备注" maxlength="200">
    <router-link class="outline link-button" to="/screens">返回画面管理</router-link>
    <button class="primary" :disabled="busy||versionStale||hasUnsavedChanges||!selected.draftVersionId" @click="publish">发布草稿</button>
    <button class="outline" :disabled="busy||versionStale||!selected.publishedVersionId" @click="unpublish">取消发布</button>
    <button class="outline" :disabled="busy||!selected.publishedVersionId" @click="showPublished">查看发布快照</button>
   </div>
  </div>
  <p v-if="versionStale" class="alert warning">画面版本状态需要核对；请在画面列表重新选择画面。</p>
  <p v-if="hasUnsavedChanges" class="alert warning">当前修改尚未保存；保存后才能发布。</p>
  <SceneVersionCompare v-if="!versionStale" :key="selected.id + '-comparison'" :screen-id="selected.id" :expected-version="selected.version" :draft-id="selected.draftVersionId" :published-id="selected.publishedVersionId" :unsaved="hasUnsavedChanges" />
  <ScreenVersions :key="selected.id" :screen-id="selected.id" :expected-version="selected.version" :can-restore="!busy && !versionStale && !hasUnsavedChanges" @restored="onVersionRestored" @restore-uncertain="onRestoreUncertain" @busy-change="onVersionBusy" />
  <template v-if="publishedPreview"><h3>发布快照</h3><ScenePreview :scene="publishedPreview" :asset-scope="{kind:'runtime',key:selected.slug,version:selected.publishedVersionId}"/></template>
  <div class="version-upload"><h3>导入版本 ZIP</h3>
  <div class="inline-form"><label>版本 ZIP（单画面版本导出包）<span class="upload-picker"><input type="file" accept=".zip" :disabled="busy||stageWriteBusy||versionStageBusy" @change="pickVersion"><span aria-hidden="true">选择文件</span><span aria-hidden="true" :title="versionFile?.name">{{ versionFile?.name || '未选择文件' }}</span></span></label><button class="outline" :disabled="busy||stageWriteBusy||versionStageBusy||!versionFile" @click="importVersionZip">暂存回导版本</button></div></div>
 </section>
 <section v-if="!selected" class="panel">
  <h2>选择画面</h2>
  <div class="cards">
   <article v-for="s in screens" :key="s.id" class="card" @click="choose(s)">
    <div class="card-body"><strong>{{s.name}}</strong><span class="sub">{{s.slug}} · v{{s.version}} · {{s.publishedVersionId?'已发布':'未发布'}}</span></div>
    <div class="card-actions"><button class="text-button" @click="choose(s)">选择</button><router-link class="text-button" :to="'/screens/'+s.id+'/versions'">版本</router-link></div>
   </article>
  </div>
  <p v-if="!screens.length" class="empty">{{busy?'正在读取…':'暂无画面'}}</p>
 </section>
</template>
<style scoped>h3{margin:24px 0 12px;font-size:14px}</style>
