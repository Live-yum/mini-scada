<script setup lang="ts">
import {onBeforeUnmount,ref} from 'vue'
import {request,type Sample} from '../../../shared/api/client'
import {normalizeRealtimeSamples} from '../../../shared/realtime/realtimeQuality'

const props=defineProps<{pointId:string;archived:boolean}>()
const labels:Record<string,string>={good:'良好',uncertain:'不确定',bad:'坏质量',stale:'陈旧',unknown:'未知'}
const sample=ref<Sample>()
const loading=ref(false),failed=ref(false)
const controller=new AbortController()
onBeforeUnmount(()=>controller.abort())
async function inspect(){
  if(loading.value||props.archived)return
  loading.value=true
  failed.value=false
  sample.value=undefined
  const id=props.pointId
  try{
    const result=await request<{items:Sample[]}>('/values/latest','POST',{pointIds:[id]},controller.signal)
    if(controller.signal.aborted)return
    if(!Array.isArray(result?.items)||result.items.length!==1||result.items[0]?.pointId!==id)throw Error()
    sample.value=normalizeRealtimeSamples(result.items,[id])[id]
  }catch{
    if(!controller.signal.aborted)failed.value=true
  }finally{
    if(!controller.signal.aborted)loading.value=false
  }
}
</script>

<template>
  <div class="point-context" role="group" aria-label="报警测点">
    <span v-if="archived">测点已归档</span>
    <button v-else class="outline" type="button" :disabled="loading" @click="inspect">
      {{ loading?'读取中…':'查看测点质量' }}
    </button>
    <router-link :to="{name:'history',query:{alarmPoint:pointId}}">查看测点趋势</router-link>
    <span v-if="failed" role="alert">测点质量读取失败，请重试。</span>
    <span v-else-if="sample" role="status">
      质量快照：{{ labels[sample.quality] || '未知' }} · 非触发时质量
      <time v-if="sample.receivedTime" :datetime="sample.receivedTime">接收于 {{sample.receivedTime}}</time>
    </span>
  </div>
</template>

<style scoped>
.point-context{display:flex;flex-wrap:wrap;align-items:center;gap:6px 12px;margin:6px 0}
.point-context span{font-size:12px;overflow-wrap:anywhere}
.point-context time{display:block}
</style>
