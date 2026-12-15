<script setup lang="ts">
import {onBeforeUnmount,onMounted,ref} from 'vue'
import {useRoute} from 'vue-router'
import {request,type Point} from '../../../shared/api/client'
import History from '../components/History.vue'

// Only an initial hint. Never replace an operator's in-progress group or start
// a history query from the URL. Resolve display metadata through the admin API.
const hint=useRoute().query.alarmPoint
const waiting=ref(hint!==undefined),warning=ref('')
const initialPoint=ref<Point>()
const controller=new AbortController()
onBeforeUnmount(()=>controller.abort())
onMounted(async()=>{
  if(hint===undefined)return
  try{
    if(typeof hint!=='string'||!/^[a-f0-9]{32}$/.test(hint))throw Error()
    const p=await request<Point>('/points/'+hint,'GET',undefined,controller.signal)
    if(!p||p.id!==hint||typeof p.code!=='string'||!p.code||typeof p.name!=='string'||typeof p.type!=='string')throw Error()
    if(!controller.signal.aborted)initialPoint.value=p
  }catch{
    if(!controller.signal.aborted)warning.value='未能定位报警测点，请手动选择。'
  }finally{
    if(!controller.signal.aborted)waiting.value=false
  }
})
</script>

<template>
  <div class="page page-fixed iot-page history-page">
    <div class="page-head visually-hidden">
      <div>
        <h1>历史趋势</h1>
      </div>
    </div>
    <p v-if="warning" role="alert">{{warning}}</p>
    <p v-if="waiting" role="status">正在定位报警测点…</p>
    <History v-else :initial-point="initialPoint" :initial-temporary="hint!==undefined" />
  </div>
</template>

<style scoped>
.history-page { gap: 10px; }
</style>
