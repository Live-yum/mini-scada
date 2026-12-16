<script setup lang="ts">
import {ref,reactive,computed} from 'vue'
import AppModal from '../../../components/ui/AppModal.vue'
import {request} from '../../../shared/api/client'

const props=defineProps<{connectionId:string;connectionName:string;enabled:boolean}>()
const emit=defineEmits<{close:[];created:[]}>()
const form=reactive({prefix:'模拟点',count:10,kind:'increment',min:0,max:100,step:1,intervalMs:1000})
const busy=ref(false),error=ref('')
const random=computed(()=>form.kind==='random')
const rangeError=computed(()=>form.min>=form.max?'最大值必须大于最小值':'')
function close(){if(!busy.value)emit('close')}
async function submit(){
 if(busy.value||rangeError.value)return
 busy.value=true
 error.value=''
 try{
  await request('/connections/'+encodeURIComponent(props.connectionId)+'/simulated-points','POST',{...form,step:random.value?undefined:form.step})
  emit('created')
 }catch(e){error.value=e instanceof Error?e.message:'创建失败'}
 finally{busy.value=false}
}
</script>
<template>
 <AppModal label="批量创建模拟点" size="medium" @dismiss="close">
  <form class="modal-card simulation" @submit.prevent="submit">
   <header><h2>批量创建模拟点</h2><button type="button" aria-label="关闭" class="text-button" :disabled="busy" @click="close">×</button></header>
   <div class="fields">
    <div class="wide channel">仿真通道 · {{connectionName}}</div>
    <label>名称前缀<input v-model.trim="form.prefix" required maxlength="26"></label>
    <label>创建数量<input v-model.number="form.count" required type="number" min="1" max="5000" title="每批 1–5000 个"></label>
    <label>变化方式<select v-model="form.kind"><option value="increment">递增</option><option value="decrement">递减</option><option value="random">随机</option></select></label>
    <label>变化周期（毫秒）<input v-model.number="form.intervalMs" type="number" min="100" max="3600000" required></label>
    <label>最小值<input v-model.number="form.min" type="number" step="any" required></label>
    <label>最大值<input v-model.number="form.max" type="number" step="any" required></label>
    <label v-if="!random">步长<input v-model.number="form.step" type="number" min="0" step="any" required></label>
    <div class="wide sub">{{random?'各点独立随机变化':form.kind==='increment'?'从最小值递增，到达最大值后循环':'从最大值递减，到达最小值后循环'}}{{enabled?'':'。启动通道后开始采集'}}</div>
    <div class="wide alert error" role="alert" v-if="error||rangeError">{{rangeError||error}}</div>
   </div>
   <footer><button class="outline" type="button" :disabled="busy" @click="close">取消</button><button class="primary" :disabled="busy||!!rangeError||(!random&&!(form.step>0))">{{busy?'创建中…':'确认创建'}}</button></footer>
  </form>
 </AppModal>
</template>
<style scoped>
.simulation{width:min(560px,100%)}
.fields{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:16px;padding:20px;overflow:auto}
.wide{grid-column:1/-1;overflow-wrap:anywhere}
.channel{font-weight:600}
.fields label{display:grid;gap:6px;min-width:0}
.fields input,.fields select{width:100%;min-width:0}
@media(max-width:480px){.fields{grid-template-columns:1fr}}
</style>
