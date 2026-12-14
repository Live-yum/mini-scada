<script setup lang="ts">
import {computed, onBeforeUnmount, onMounted, ref, watch} from 'vue'
import {download, request} from '../../../shared/api/client'
import {validateVersionPage, type ScreenVersionItem, type ScreenVersionPage} from '../screenVersionPage'
import {formatInZone, zoneLabel} from '../../../shared/time/time'
import {configuredTimeZone} from '../../../shared/time/timeZone'

const props = defineProps<{screenId:string; expectedVersion:number; canRestore:boolean}>()
const emit = defineEmits<{
  restored:[result:{screenId:string;versionId:string;screenVersion:number}]
  'restore-uncertain':[screenId:string]
  'busy-change':[busy:boolean]
}>()
const items=ref<ScreenVersionItem[]>([]), next=ref<string|null>(null), current=ref<string|null>(null), previous=ref<(string|null)[]>([])
const listVersion=ref<number|null>(null), listBusy=ref(false), restoring=ref(false), exporting=ref(false), loaded=ref(false), error=ref(''), exportError=ref(''), notice=ref(''), restoreBlocked=ref(false)
const canSubmit=computed(()=>props.canRestore && Number.isSafeInteger(props.expectedVersion+1) && !restoring.value && !listBusy.value && !restoreBlocked.value && !error.value && loaded.value && listVersion.value===props.expectedVersion)
let active=true, sequence=0, pending:AbortController|undefined, exportPending:AbortController|undefined

async function load(cursor:string|null) {
  const target=props.screenId, requestNumber=++sequence
  pending?.abort()
  const controller=new AbortController(); pending=controller; listBusy.value=true
  const timer=setTimeout(()=>controller.abort(),10000)
  try {
    const result=validateVersionPage(await request<ScreenVersionPage>(`/screens/${encodeURIComponent(target)}/versions?limit=50${cursor===null?'':`&before=${encodeURIComponent(cursor)}`}`,'GET',undefined,controller.signal),cursor)
    if(!active || target!==props.screenId || requestNumber!==sequence)return false
    items.value=result.items; next.value=result.nextBefore; current.value=cursor; listVersion.value=result.screenVersion; loaded.value=true; error.value=''
    return true
  } catch(e) {
    if(active && target===props.screenId && requestNumber===sequence)error.value=controller.signal.aborted?'读取版本超时':e instanceof Error?e.message:'读取版本失败'
    return false
  } finally {
    clearTimeout(timer)
    if(pending===controller)pending=undefined
    if(active && requestNumber===sequence)listBusy.value=false
  }
}
async function refresh(){if(restoring.value)return;if(await load(null))previous.value=[]}
async function older(){const cursor=next.value, prior=current.value;if(cursor!==null && !restoring.value && await load(cursor))previous.value.push(prior)}
async function newer(){const cursor=previous.value[previous.value.length-1];if(previous.value.length && !restoring.value && await load(cursor??null))previous.value.pop()}
// 版本创建时间是 UTC 瞬间；按系统配置时区显示。
function formatTime(ms:number){return formatInZone(ms,configuredTimeZone.value)}

async function exportVersion(item:ScreenVersionItem){
  if(exporting.value || !/^[a-f0-9]{32}$/.test(item.id))return
  const target=props.screenId, controller=new AbortController(), timer=setTimeout(()=>controller.abort(),30000)
  exportPending=controller;exporting.value=true;exportError.value='';notice.value=''
  try {
    const blob=await download(`/screens/${encodeURIComponent(target)}/export`,{versionId:item.id},controller.signal)
    if(!active || props.screenId!==target || controller.signal.aborted)return
    if(blob.type.split(';')[0]!=='application/zip' || blob.size===0)throw Error('导出响应不是有效 ZIP 文件')
    const url=URL.createObjectURL(blob), link=document.createElement('a')
    try {link.href=url;link.download=`screen-${item.id}.zip`;link.click()} finally {setTimeout(()=>URL.revokeObjectURL(url),1000)}
    notice.value='已发起所选版本及资源的下载'
  } catch(e) {
    if(active && props.screenId===target)exportError.value=controller.signal.aborted?'导出超时或已取消':e instanceof Error?e.message:'导出失败'
  } finally {
    clearTimeout(timer);if(exportPending===controller){exportPending=undefined;if(active)exporting.value=false}
  }
}

async function restore(item:ScreenVersionItem){
  if(!canSubmit.value)return
  if(!confirm(`将版本 ${item.revision} 复制为新的草稿？当前草稿会被替换，已发布画面保持不变。`))return
  if(!canSubmit.value)return
  const target=props.screenId, expected=props.expectedVersion
  restoring.value=true;restoreBlocked.value=true;error.value='';notice.value='';emit('busy-change',true)
  const controller=new AbortController(), timer=setTimeout(()=>controller.abort(),30000)
  try {
    const result=await request<{versionId:string;screenVersion:number}>(`/screens/${encodeURIComponent(target)}/versions/${encodeURIComponent(item.id)}/restore`,'POST',{expectedVersion:expected},controller.signal)
    if(!result || typeof result.versionId!=='string' || !/^[a-f0-9]{32}$/.test(result.versionId) || result.screenVersion!==expected+1)throw Error('恢复响应无效')
    emit('restored',{screenId:target,versionId:result.versionId,screenVersion:result.screenVersion})
    if(active && props.screenId===target)notice.value='已创建新草稿；正在等待画面重新加载。'
  } catch(e) {
    emit('restore-uncertain',target)
    if(active && props.screenId===target)error.value=`${controller.signal.aborted?'恢复请求超时':e instanceof Error?e.message:'恢复请求失败'}；结果可能已提交，请重新加载画面核对。`
  } finally {
    clearTimeout(timer);restoring.value=false;emit('busy-change',false)
    if(active && props.screenId!==target)void refresh()
  }
}

watch(()=>props.screenId,()=>{sequence++;pending?.abort();exportPending?.abort();exporting.value=false;items.value=[];next.value=null;current.value=null;previous.value=[];listVersion.value=null;loaded.value=false;error.value='';exportError.value='';notice.value='';restoreBlocked.value=false;void refresh()})
watch(()=>props.expectedVersion,(value,old)=>{if(value!==old){restoreBlocked.value=false;notice.value='';void refresh()}})
onMounted(()=>void refresh())
onBeforeUnmount(()=>{active=false;sequence++;pending?.abort();exportPending?.abort()})
</script>

<template>
  <section class="version-history">
    <div class="panel-head"><div><h3>画面版本</h3><p class="sub">恢复只生成新草稿，不影响线上版本。</p></div><button type="button" class="outline" :disabled="listBusy || restoring" @click="refresh">刷新版本</button></div>
    <p v-if="error" class="alert error" role="alert">{{error}}<template v-if="loaded">；下方仍为上次成功读取的版本。</template></p>
    <p v-if="exportError" class="alert error" role="alert">{{exportError}}</p>
    <p v-if="notice" class="visually-hidden">{{notice}}</p>
    <p v-if="loaded && listVersion !== expectedVersion" class="alert warning">画面版本已变化，请重新选择画面并核对后再恢复。</p>
    <p v-else-if="!Number.isSafeInteger(expectedVersion+1)" class="alert warning">画面版本号超出浏览器安全范围，无法恢复。</p>
    <p v-else-if="!canRestore" class="sub">请先保存或放弃当前修改，并确认画面版本状态，然后再恢复。</p>
    <p v-if="listBusy && loaded" class="sub">正在读取；当前显示上次成功读取的版本。</p>
    <div class="table-wrap"><table><thead><tr><th>修订版本</th><th>创建时间 <small>{{ zoneLabel(configuredTimeZone) }}</small></th><th>状态</th><th>操作</th></tr></thead><tbody>
      <tr v-for="item in items" :key="item.id"><td class="revision-index">v{{item.revision}}</td><td>{{formatTime(item.createdMs)}}<div v-if="item.publishedMs" class="sub" style="white-space:normal;overflow-wrap:anywhere">最近发布 {{formatTime(item.publishedMs)}} · {{item.publisher}} {{item.publishNote}}</div></td><td><div class="revision-state"><span v-if="item.draft" class="tag">当前草稿</span><span v-if="item.published" class="tag good">当前发布</span><span v-if="!item.draft&&!item.published" class="sub">历史版本</span></div></td><td class="revision-actions"><button type="button" class="text-button" :disabled="!canSubmit" @click="restore(item)">恢复为草稿</button> <slot name="version-action" :item="item" /> <button type="button" class="text-button" :disabled="exporting" @click="exportVersion(item)">{{exporting?'导出中…':'导出 ZIP'}}</button></td></tr>
      <tr v-if="!items.length"><td colspan="4" class="empty">{{listBusy?'正在读取…':error&&!loaded?'读取失败':'暂无版本'}}</td></tr>
    </tbody></table></div>
    <div v-if="previous.length || next!==null" class="quick"><button type="button" class="outline" :disabled="listBusy || restoring || !previous.length" @click="newer">较新版本</button><button type="button" class="outline" :disabled="listBusy || restoring || next===null" @click="older">较早版本</button></div>
  </section>
</template>
