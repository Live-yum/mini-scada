<script setup lang="ts">
import {computed,onBeforeUnmount,ref,shallowRef,watch} from 'vue'
import {request} from '../../../shared/api/client'
import {compareSavedScenes} from '../sceneVersionCompare'

const props=defineProps<{screenId:string; expectedVersion:number; draftId?:string|null; publishedId?:string|null; unsaved:boolean; historical?:{id:string;revision:string}}>()
const busy=ref(false), error=ref(''), result=shallowRef<ReturnType<typeof compareSavedScenes>|null>(null)
const pageSize=50
const currentPage=ref(0)
const pageCount=computed(()=>Math.ceil((result.value?.rows.length??0)/pageSize))
const visibleRows=computed(()=>result.value?.rows.slice(currentPage.value*pageSize,(currentPage.value+1)*pageSize)??[])
const names={added:'新增',removed:'删除',changed:'修改'}
const validId=(value:unknown):value is string=>typeof value==='string' && /^[a-f0-9]{32}$/.test(value)
const candidateId=computed(()=>props.historical?.id??props.draftId)
const available=computed(()=>validId(props.screenId) && validId(candidateId.value) && validId(props.publishedId) && candidateId.value!==props.publishedId)
const equalVersions=computed(()=>validId(candidateId.value) && candidateId.value===props.publishedId)
const label=computed(()=>props.historical?`历史修订 ${props.historical.revision} 与发布差异`:'草稿与发布差异')
let pending:AbortController|undefined
let epoch=0
function clear() {
  epoch++; pending?.abort();pending=undefined
  busy.value=false;error.value='';result.value=null;currentPage.value=0
}
watch(()=>[props.screenId,props.expectedVersion,props.draftId,props.publishedId,candidateId.value],clear,{flush:'sync'})
onBeforeUnmount(clear)

async function compare() {
  if (!available.value || busy.value) return
  const {screenId,expectedVersion,draftId,publishedId,historical}=props
  const candidate=candidateId.value!
  const base='/screens/'+encodeURIComponent(screenId)
  const op=++epoch
  const controller=new AbortController()
  pending=controller
  busy.value=true;error.value='';result.value=null;currentPage.value=0
  const timer=setTimeout(()=>controller.abort(),12000)
  try {
    type Detail = {scene:unknown;version:{id:string;draft:boolean;published:boolean}}
    const read=(versionId:string)=>request<Detail>(base+'/versions/'+encodeURIComponent(versionId),'GET',undefined,controller.signal)
    const [published,comparison]=await Promise.all([read(publishedId!),read(candidate)])
    // Keep the result tied to the current pointers even when another session
    // saves or publishes while the two immutable snapshots are being fetched.
    const latest=await request<{id:string;version:number;draftVersionId:string;publishedVersionId:string}>(base,'GET',undefined,controller.signal)
    if(op!==epoch)return
    if(!published || !comparison || published.version?.id!==publishedId || comparison.version?.id!==candidate ||
       !published.version.published || (!historical && !comparison.version.draft) || latest?.id!==screenId ||
       latest.version!==expectedVersion || latest.draftVersionId!==draftId || latest.publishedVersionId!==publishedId) {
      throw Error('草稿或发布版本已变化，请刷新画面后再比较')
    }
    result.value=compareSavedScenes(published.scene,comparison.scene)
  } catch(e) {
    if(op===epoch)error.value=controller.signal.aborted?'比较超时，请重试':e instanceof Error?e.message:'无法比较画面版本'
  } finally {
    clearTimeout(timer)
    if(pending===controller){pending=undefined;busy.value=false}
  }
}
</script>

<template>
 <section class="version-comparison" :aria-label="label">
  <div class="panel-head">
   <h3>{{label}}</h3>
   <button v-if="available" type="button" class="outline" :disabled="busy" @click="compare">{{busy?'正在比较…':historical?'比较历史与线上':'比较已保存版本'}}</button>
  </div>
  <p v-if="equalVersions" class="sub">{{historical?'所选修订就是线上版本。':'已保存草稿与发布版本相同。'}}</p>
  <p v-else-if="!available" class="sub">{{!publishedId?'当前画面尚未发布，没有线上版本可对照。':'没有可对照的已保存版本。'}}</p>
  <p v-if="unsaved&&!historical" class="sub">比较不包含尚未保存的修改。</p>
  <p v-if="error" class="alert error" role="alert">{{error}}</p>
  <template v-if="result">
   <p role="status">新增 {{result.counts.added}} · 删除 {{result.counts.removed}} · 修改 {{result.counts.changed}}</p>
   <p v-if="result.documentChanges.length">画面设置：{{result.documentChanges.join('、')}}</p>
   <p v-else-if="!result.rows.length" class="sub">两个版本的画面内容一致。</p>
   <div v-if="result.rows.length" class="table-wrap"><table>
    <thead><tr><th>图元 ID</th><th>差异</th><th>改动内容</th></tr></thead>
    <tbody><tr v-for="row in visibleRows" :key="row.id"><td>{{row.id}}</td><td>{{names[row.kind]}}</td><td>{{row.fields.join('、') || '—'}}</td></tr></tbody>
   </table></div>
   <div v-if="pageCount>1" class="quick">
    <button type="button" class="outline" :disabled="currentPage===0" @click="currentPage--">上一页差异</button>
    <span>第 {{currentPage+1}} / {{pageCount}} 页</span>
    <button type="button" class="outline" :disabled="currentPage+1>=pageCount" @click="currentPage++">下一页差异</button>
   </div>
  </template>
 </section>
</template>
