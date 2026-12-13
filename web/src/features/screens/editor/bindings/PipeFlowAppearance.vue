<script setup lang="ts">
import {computed,onBeforeUnmount,onMounted,ref,watch} from 'vue'
import {PIPE_FLOW_RATE_MIN,PIPE_FLOW_RATE_MAX,pipeFlowMotion,readPipeFlowAppearance,type PipeFlowAppearance} from '../../../../shared/scene/model/pipeFlow'
import {record} from '../editorSceneModel'

const props=defineProps<{object:Record<string,unknown>;disabled:boolean}>()
const emit=defineEmits<{apply:[id:string,value:PipeFlowAppearance]}>()
const current=computed(()=>readPipeFlowAppearance(props.object.style))
const rate=ref<number|string>(1), reverse=ref(false), preview=ref(false), hidden=ref(false)
watch(()=>[props.object.id,current.value.rate,current.value.reverse] as const,([id,r,d],old)=>{
 if(!old||old[0]!==id)preview.value=false
 rate.value=r;reverse.value=d
},{immediate:true})
const valid=computed(()=>typeof rate.value==='number'&&Number.isFinite(rate.value)&&rate.value>=PIPE_FLOW_RATE_MIN&&rate.value<=PIPE_FLOW_RATE_MAX)
const changed=computed(()=>rate.value!==current.value.rate||reverse.value!==current.value.reverse)
const appearance=computed(()=>({rate:valid.value?Number(rate.value):current.value.rate,reverse:reverse.value}))
const style=computed(()=>record(props.object.style))
const color=computed(()=>{
 const stroke=style.value.stroke
 return typeof stroke==='string'&&/^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i.test(stroke)?stroke:'#56aaf7'
})
const curve=computed(()=>{
 const geometry=record(props.object.geometry)
 if(!Array.isArray(geometry.points))return 'M12 32 H212'
 // A preview has a small viewport and no need to redraw huge imported paths.
 const points=geometry.points.slice(0,1000).map(raw=>{
  const p=record(raw)
  return Number.isFinite(p.x)&&Number.isFinite(p.y)?{x:Number(p.x),y:Number(p.y)}:null
 }).filter((p):p is {x:number;y:number}=>p!==null)
 if(points.length<2)return 'M12 32 H212'
 const minX=Math.min(...points.map(p=>p.x)),minY=Math.min(...points.map(p=>p.y))
 const width=Math.max(...points.map(p=>p.x))-minX,height=Math.max(...points.map(p=>p.y))-minY
 const scale=Math.min(204/Math.max(1,width),30/Math.max(1,height))
 const x=(224-width*scale)/2,y=(44-height*scale)/2
 const round=(n:number)=>Math.round(n*100)/100
 return points.map((p,i)=>(i?'L':'M')+round(x+(p.x-minX)*scale)+' '+round(y+(p.y-minY)*scale)).join(' ')
})
const previewStyle=computed(()=>{
 const motion=pipeFlowMotion(appearance.value,1)
 return {'--period':(motion.cycle/Math.abs(motion.step)*.12)+'s','--shift':(motion.step<0?-motion.cycle:motion.cycle)+'px'}
})
function observeVisibility(){hidden.value=document.hidden}
onMounted(()=>{if(typeof document!=='undefined'){observeVisibility();document.addEventListener('visibilitychange',observeVisibility)}})
onBeforeUnmount(()=>{if(typeof document!=='undefined')document.removeEventListener('visibilitychange',observeVisibility)})
function apply(){
 if(!valid.value||!changed.value||props.disabled||typeof props.object.id!=='string')return
 emit('apply',props.object.id,appearance.value)
}
</script>

<template>
 <section class="flow-appearance" aria-label="流动外观">
  <h4>流动外观</h4>
  <label>流动速度 <input v-model.number="rate" type="number" min="0.25" max="4" step="any" :aria-invalid="!valid" aria-describedby="flow-rate-hint">×</label>
  <label><input v-model="reverse" type="checkbox"> 反转图形方向</label>
  <small id="flow-rate-hint">0.25–4 倍；数据质量无效时仍按绑定规则停动。</small>
  <div class="flow-actions">
   <button type="button" class="outline" @click="preview=!preview">{{preview?'关闭临时预览':'临时预览'}}</button>
   <button type="button" class="primary" :disabled="disabled||!valid||!changed" @click="apply">应用到草稿</button>
  </div>
  <div v-if="preview" class="flow-sample" :style="previewStyle" :data-reversed="reverse" :data-rate="appearance.rate" aria-label="流动动画示例">
   <svg viewBox="0 0 224 44" role="img" aria-label="使用模拟正向信号的管道">
    <path :d="curve" fill="none" stroke="#bdc7d1" stroke-width="7" stroke-linecap="round"/>
    <path :d="curve" fill="none" :stroke="color" stroke-width="5" stroke-dasharray="8 4" :class="{motion:!hidden&&valid}"/>
   </svg>
   <small>仅用模拟正向信号；调速和关闭预览不会写入草稿。</small>
  </div>
 </section>
</template>
<style scoped>
.flow-appearance{display:grid;gap:6px;padding:6px 0;border-top:1px solid var(--c-line)}
.flow-appearance h4{margin:0}
.flow-appearance label,.flow-actions{display:flex;align-items:center;gap:6px}
.flow-appearance input[type=number]{width:60px;min-height:26px}
.flow-appearance small{color:var(--c-muted)}
.flow-sample{padding:5px;background:var(--c-panel-2);border-radius:var(--radius)}
.flow-sample svg{display:block;width:100%;height:auto;max-height:56px}
.motion{animation:flow-preview var(--period) linear infinite}
@keyframes flow-preview{to{stroke-dashoffset:var(--shift)}}
@media(prefers-reduced-motion:reduce){.motion{animation:none}}
</style>
