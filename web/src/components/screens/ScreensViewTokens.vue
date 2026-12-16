<script setup lang="ts">
// Read-only share tokens for the selected screen's published version. Owns the
// 令牌列表/签发/撤销状态；校验与复制逻辑位于 viewTokens.ts。
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { request } from '../../shared/api/client'
import { formatInZone } from '../../shared/time/time'
import { configuredTimeZone } from '../../shared/time/timeZone'
import type { Screen, ViewToken } from '../../features/screens/types'
import {
  TOKEN_CLIPBOARD_DENIED_NOTICE, TOKEN_COPIED_NOTICE, TOKEN_REVOKE_CONFIRM,
  TOKEN_REVOKED_NOTICE, linkStatus, linkRequest, validateTokenResponse, viewTokenLink as buildViewTokenLink,
} from '../../features/screens/viewTokens'

const props = defineProps<{ screen: Screen; blocked?:boolean }>()
const emit=defineEmits<{ 'busy-change':[busy:boolean] }>()
const tokens=ref<ViewToken[]>([])
const hours=ref(24), unlimited=ref(false)
const issued=ref<{id:string;token:string;expiresMs?:number}>()
const busy=ref(false), loading=ref(false), loadFailed=ref(false)
watch(busy,value=>emit('busy-change',value),{flush:'sync'})
const notice=ref(''), error=ref('')
const local=typeof location!=='undefined' && ['localhost','127.0.0.1','[::1]'].includes(location.hostname)
const now=ref(Date.now())
const active=computed(()=>tokens.value.filter(t=>linkStatus(t,now.value)==='有效'))
const link=computed(()=>issued.value && (!issued.value.expiresMs || issued.value.expiresMs>now.value)
  ? buildViewTokenLink(location.origin,props.screen.slug,issued.value.token) : '')
const path='/screens/'+props.screen.id+'/tokens'
let timer:number
onMounted(()=>{
  void load()
  if(typeof location!=='undefined') timer=window.setInterval(()=>{now.value=Date.now()},15000)
})
onUnmounted(()=>{if(timer!=null) window.clearInterval(timer)})

async function load(){
  loading.value=true
  try {
    const result=await request<{items:ViewToken[]}>(path)
    tokens.value=result.items??[]
    now.value=Date.now()
    loadFailed.value=false
  } catch { loadFailed.value=true }
  finally { loading.value=false }
}
async function issue(){
  if(busy.value || props.blocked || !props.screen.publishedVersionId)return
  busy.value=true
  notice.value=error.value=''
  try {
    const result=await request<{id:string;token:string;expiresMs?:number}>(path,'POST',linkRequest(hours.value,unlimited.value))
    if(!validateTokenResponse(result))throw Error('分享链接无效')
    issued.value=result
    await load()
  } catch(e){error.value=e instanceof Error?e.message:'创建失败'}
  finally {busy.value=false}
}
async function revoke(id:string){
  if(busy.value||!confirm(TOKEN_REVOKE_CONFIRM))return
  busy.value=true
  notice.value=error.value=''
  try {
    await request(path+'/'+id,'DELETE')
    if(issued.value?.id===id)issued.value=undefined
    notice.value=TOKEN_REVOKED_NOTICE
    await load()
  } catch(e){error.value=e instanceof Error?e.message:'撤销失败'}
  finally {busy.value=false}
}
async function copy(){
  try {await navigator.clipboard.writeText(link.value);notice.value=TOKEN_COPIED_NOTICE}
  catch {notice.value=TOKEN_CLIPBOARD_DENIED_NOTICE}
}
</script>
<template>
 <section class="panel share-panel" aria-label="免登录访问">
  <header>
   <h2>免登录访问</h2>
   <span v-if="!loading&&!loadFailed" class="tag" :class="{good:active.length}">{{active.length?'有效链接 '+active.length:'暂无有效链接'}}</span>
  </header>
  <p class="sub">{{screen.publishedVersionId?'拿到链接的人可以只读查看已发布画面。重新发布或取消发布后，旧链接自动失效。':'请先发布草稿，再生成免登录链接。'}}</p>
  <form @submit.prevent="issue">
   <label>有效期（小时）<input v-model.number="hours" required type="number" min="1" max="8760" :disabled="unlimited||busy||!screen.publishedVersionId"></label>
   <label><input v-model="unlimited" type="checkbox" :disabled="busy||!screen.publishedVersionId">无限期</label>
   <button type="submit" class="primary" :disabled="blocked||busy||loading||!screen.publishedVersionId">生成免登录链接</button>
  </form>
  <p class="sub">画面在线时自动续期。连续 12 小时未续期，需重新打开原链接。</p>
  <p v-if="local" class="local">当前地址仅限本机。跨设备分享时，请从其他人也能访问的服务地址打开此页。</p>
  <p v-if="error" role="alert" class="alert error">{{error}}</p>
  <div v-if="link" class="result">
   <strong>链接仅显示一次，请及时复制</strong>
   <div><input aria-label="分享链接" readonly :value="link" @focus="($event.target as HTMLInputElement).select()"><button class="outline" @click="copy">复制分享链接</button></div>
  </div>
  <p v-if="notice" role="status">{{notice}}</p>
  <p v-if="loadFailed" role="alert">无法读取分享记录 <button class="text-button" :disabled="loading" @click="load">重试</button></p>
  <div v-else-if="tokens.length" class="table-wrap">
   <table><thead><tr><th>创建时间</th><th>到期时间</th><th>状态</th><th>操作</th></tr></thead>
    <tbody><tr v-for="t in tokens" :key="t.id">
     <td>{{formatInZone(t.createdMs,configuredTimeZone)}}</td>
     <td>{{t.expiresMs?formatInZone(t.expiresMs,configuredTimeZone):'无限期'}}</td>
     <td><span :class="{valid:linkStatus(t,now)==='有效'}">{{linkStatus(t,now)}}</span></td>
     <td><button v-if="linkStatus(t,now)==='有效'" class="text-button" :disabled="busy" @click="revoke(t.id)">撤销</button><span v-else>—</span></td>
    </tr></tbody>
   </table>
  </div>
 </section>
</template>
<style scoped>
.share-panel{min-height:100%;display:flex;flex-direction:column;gap:12px}
header,form,label,.result div{display:flex;align-items:center;gap:10px;flex-wrap:wrap}
h2,p,.share-panel .sub{margin:0}
h2{font-size:16px}
label{font-size:13px;gap:4px}
label input[type=number]{width:94px}
label input[type=checkbox]{width:15px;height:15px;accent-color:var(--c-primary)}
.local{font-size:12px;color:var(--c-warn)}
.result{padding:12px;background:var(--c-primary-soft);border-radius:6px;font-size:13px}
.result div{margin-top:8px}
.result input{flex:1;min-width:100px}
.share-panel .table-wrap{overflow:auto;max-height:220px}
.share-panel :is(td,th){padding:8px 10px;font-size:12px;white-space:nowrap}
.valid{color:var(--c-ok)}
</style>
