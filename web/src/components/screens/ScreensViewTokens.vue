<script setup lang="ts">
// Read-only share tokens for the selected screen's published version. Owns the
// 令牌列表/签发/撤销状态；校验与复制逻辑位于 viewTokens.ts。
import { ref, watch } from 'vue'
import { request } from '../../shared/api/client'
import { formatInZone } from '../../shared/time/time'
import { configuredTimeZone } from '../../shared/time/timeZone'
import type { Screen, ViewToken } from '../../features/screens/types'
import {
  TOKEN_CLIPBOARD_DENIED_NOTICE, TOKEN_COPIED_NOTICE, TOKEN_ISSUED_NOTICE, TOKEN_REVOKE_CONFIRM,
  TOKEN_REVOKED_NOTICE, parseTokenHours, validateTokenResponse, viewTokenLink as buildViewTokenLink,
} from '../../features/screens/viewTokens'

const props = defineProps<{ screen: Screen }>()
const viewTokens = ref<ViewToken[]>([]), tokenExpiryHours = ref(24), newViewToken = ref(''), tokenBusy = ref(false), tokenNotice = ref(''), tokenError = ref('')
async function loadViewTokens(){const id=props.screen?.id;if(!id){viewTokens.value=[];return}try{const data=await request<{items:ViewToken[]}>(`/screens/${id}/tokens`);viewTokens.value=Array.isArray(data.items)?data.items:[]}catch{viewTokens.value=[]}}
async function issueViewToken(){if(!props.screen||tokenBusy.value)return;tokenBusy.value=true;tokenError.value='';tokenNotice.value='';try{const hours=parseTokenHours(tokenExpiryHours.value);const result=await request<{id:string;token:string}>(`/screens/${props.screen.id}/tokens`,'POST',{expiresInHours:hours});if(!validateTokenResponse(result))throw Error('令牌响应无效');newViewToken.value=result.token;tokenNotice.value=TOKEN_ISSUED_NOTICE;await loadViewTokens()}catch(e){tokenError.value=e instanceof Error?e.message:'创建令牌失败'}finally{tokenBusy.value=false}}
async function revokeToken(id:string){if(tokenBusy.value)return;if(!confirm(TOKEN_REVOKE_CONFIRM))return;tokenBusy.value=true;tokenError.value='';try{await request(`/screens/${props.screen?.id}/tokens/${id}`,'DELETE');await loadViewTokens();tokenNotice.value=TOKEN_REVOKED_NOTICE}catch(e){tokenError.value=e instanceof Error?e.message:'撤销失败'}finally{tokenBusy.value=false}}
function viewTokenLink(token:string){return buildViewTokenLink(location.origin,props.screen?.slug,token)}
async function copyViewTokenLink(){try{await navigator.clipboard.writeText(viewTokenLink(newViewToken.value));tokenNotice.value=TOKEN_COPIED_NOTICE}catch{tokenNotice.value=TOKEN_CLIPBOARD_DENIED_NOTICE}}
watch(()=>props.screen?.id,()=>{newViewToken.value='';tokenNotice.value='';tokenError.value='';void loadViewTokens()},{immediate:true})
</script>
<template>
<section class="panel share-panel"><h2>只读分享令牌</h2><p class="sub">重新发布或取消发布会撤销旧令牌。新令牌仅显示一次，请及时复制。</p><div class="inline-form"><label>有效期（小时）<input v-model.number="tokenExpiryHours" type="number" min="1" max="8760" :disabled="tokenBusy"></label><button type="button" class="primary" :disabled="tokenBusy || !screen.publishedVersionId" @click="issueViewToken">创建只读令牌</button></div><p v-if="tokenError" class="alert error" role="alert">{{tokenError}}</p><p v-if="tokenNotice" class="alert success" role="status">{{tokenNotice}}</p><div v-if="newViewToken"><p class="sub">令牌（仅此一次）：<code style="word-break:break-all">{{newViewToken}}</code></p><p class="sub">分享链接：<code style="word-break:break-all">{{viewTokenLink(newViewToken)}}</code></p><button type="button" class="outline" @click="copyViewTokenLink">复制分享链接</button></div><p v-if="!viewTokens.length" class="sub">尚未创建令牌。</p><div v-else class="table-wrap"><table><thead><tr><th>创建时间</th><th>过期时间</th><th>状态</th><th>操作</th></tr></thead><tbody><tr v-for="item in viewTokens" :key="item.id"><td>{{formatInZone(item.createdMs, configuredTimeZone)}}</td><td>{{item.expiresMs?formatInZone(item.expiresMs, configuredTimeZone):'不过期（会话仍有 12 小时上限）'}}</td><td>{{item.revoked?'已撤销':'有效'}}</td><td><button type="button" class="text-button" :disabled="tokenBusy||item.revoked" @click="revokeToken(item.id)">撤销</button></td></tr></tbody></table></div></section>
</template>
