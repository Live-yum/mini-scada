<script setup lang="ts">
import {computed, onBeforeUnmount, ref, watch} from 'vue'
import {upload} from '../../../shared/api/client'

type ImageMeta={hash:string;mime:string;size:number;width:number;height:number}
const props=defineProps<{screenId:string;disabled?:boolean}>()
const emit=defineEmits<{uploaded:[meta:ImageMeta]}>()
const file=ref<File|null>(null), result=ref<ImageMeta|null>(null), error=ref(''), notice=ref(''), busy=ref(false), inputKey=ref(0)
let sequence=0, active=true, pending:AbortController|undefined
const maxBytes=50*1024*1024
const reference=computed(()=>{
 const image=result.value
 if(!image)return ''
 return JSON.stringify({assets:[{hash:image.hash,mime:image.mime,kind:'image'}],objects:[{id:`image-${image.hash.slice(0,12)}`,type:'image',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:image.width,height:image.height,assetHash:image.hash},style:{},bindings:[],actions:[]}]},null,2)
})
function reset(){sequence++;pending?.abort();pending=undefined;file.value=null;result.value=null;error.value='';notice.value='';busy.value=false;inputKey.value++}
function pick(event:Event){
 file.value=(event.target as HTMLInputElement).files?.[0]||null;result.value=null;error.value='';notice.value=''
}
function validFile(value:File){
 return (value.type==='image/png'||value.type==='image/jpeg'||(!value.type&&/\.(png|jpe?g)$/i.test(value.name))) && value.size>0 && value.size<=maxBytes
}
function validResponse(value:unknown, uploaded:File):value is ImageMeta{
 if(!value||typeof value!=='object')return false
 const item=value as ImageMeta
 return /^[0-9a-f]{64}$/.test(item.hash) && (item.mime==='image/png'||item.mime==='image/jpeg') && Number.isSafeInteger(item.size) && item.size===uploaded.size && Number.isSafeInteger(item.width) && Number.isSafeInteger(item.height) && item.width>0 && item.height>0 && item.width*item.height<=40000000
}
async function send(){
 const selected=file.value, screenId=props.screenId
 if(!selected||busy.value||props.disabled)return
 if(!/^[0-9a-f]{32}$/.test(screenId)){error.value='画面标识无效';return}
 if(!validFile(selected)){error.value='请选择不超过 50 MiB 的 PNG 或 JPEG 图片';return}
 const current=++sequence, controller=new AbortController();pending=controller;busy.value=true;error.value='';notice.value='';result.value=null
 const timer=setTimeout(()=>controller.abort(),120000)
 try{
  const form=new FormData();form.append('file',selected)
  const response=await upload<unknown>(`/screens/${screenId}/assets`,form,controller.signal)
  if(!active||current!==sequence||screenId!==props.screenId)return
  if(controller.signal.aborted)throw Error('上传请求超时')
  if(!validResponse(response,selected))throw Error('图片上传响应无效')
  result.value=response;notice.value='图片已上传；请将以下引用加入 Scene JSON 并保存草稿。';emit('uploaded',response)
 }catch(e){
  if(active&&current===sequence&&screenId===props.screenId)error.value=controller.signal.aborted?'上传请求超时':e instanceof Error?e.message:'图片上传失败'
 }finally{
  clearTimeout(timer)
  if(pending===controller)pending=undefined
  if(active&&current===sequence)busy.value=false
 }
}
async function copy(){
 const value=reference.value, current=sequence
 try{
  if(!navigator.clipboard?.writeText)throw Error('clipboard unavailable')
  await navigator.clipboard.writeText(value)
  if(active&&current===sequence)notice.value='引用已复制；请合并到 Scene JSON 并保存草稿。'
 }catch{if(active&&current===sequence)notice.value='无法自动复制，请手动选择并复制下方文本。'}
}
watch(()=>props.screenId,reset,{flush:'sync'})
onBeforeUnmount(()=>{active=false;reset()})
</script>

<template>
 <section class="image-upload">
  <h3>上传图片资源</h3>
  <p class="sub">选择 PNG 或 JPEG 图片（最大 50 MiB）。运行画面单张图片最多 1600 万像素，全部图片合计最多 3200 万像素。上传后将资源条目合并到 Scene 顶层 assets，将图元条目合并到 objects；按实际画面修改图层 ID、图元 ID、位置与大小，然后保存草稿。上传不会自动保存或发布画面。</p>
  <div class="inline-form"><label>选择图片<input :key="inputKey" type="file" accept="image/png,image/jpeg,.png,.jpg,.jpeg" :disabled="busy||disabled" @change="pick"></label><button type="button" class="outline" :disabled="!file||busy||disabled" @click="send">{{busy?'上传中…':'上传图片'}}</button></div>
  <p v-if="error" class="alert error" role="alert">{{error}}</p><p v-if="notice" class="visually-hidden">{{notice}}</p>
  <template v-if="result"><p>SHA-256：<code>{{result.hash}}</code> · {{result.mime}} · {{result.width}} × {{result.height}} · {{result.size}} 字节</p><p v-if="result.width*result.height>16000000" class="alert warning">图片超过当前画面渲染的 1600 万像素限制，无法在画面中显示；请缩小后重新上传。</p><label>Scene JSON 引用<textarea readonly :value="reference" aria-label="Scene JSON 图片引用" style="display:block;width:100%;min-height:260px;font:13px monospace"></textarea></label><button type="button" class="outline" @click="copy">复制引用</button></template>
 </section>
</template>
