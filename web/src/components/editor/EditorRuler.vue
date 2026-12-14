<script setup lang="ts">
import {computed} from 'vue'

const props=withDefaults(defineProps<{start?:number;length:number;zoom:number;scroll:number;pad:number;viewport:number;vertical?:boolean}>(),{vertical:false,start:0})
const STEPS=[10,20,25,50,100,200,250,500,1000,2000,5000]
const step=computed(()=>{const scale=Number.isFinite(props.zoom)&&props.zoom>0?props.zoom:1;for(const candidate of STEPS){if(candidate*scale>=64)return candidate}return 10000})
const minor=computed(()=>step.value/5)
const ticks=computed(()=>{
 const total=Number.isFinite(props.length)&&props.length>0?props.length:0
 const scale=Number.isFinite(props.zoom)&&props.zoom>0?props.zoom:1
 const offset=Number.isFinite(props.scroll)?props.scroll:0
 const inset=Number.isFinite(props.pad)?props.pad:0
 const visible=Number.isFinite(props.viewport)&&props.viewport>0?props.viewport:600
 const unit=minor.value>0?minor.value:10
 const result:Array<{pos:number;label:string;major:boolean}>=[]
 const start=Math.max(Math.ceil(props.start/unit),Math.floor((offset-inset-40)/(unit*scale)))
 const end=Math.min(Math.floor((props.start+total)/unit),Math.ceil((offset-inset+visible+40)/(unit*scale)))
 for(let index=start;index<=end;index++){
  const value=index*unit
  if(value>props.start+total+0.5)break
  const pos=inset+value*scale-offset
  if(pos<-40||pos>visible+40)continue
  const major=Math.abs(value/step.value-Math.round(value/step.value))<1e-6
  result.push({pos,label:major?String(Math.round(value)):'',major})
 }
 return result
})
</script>
<template>
 <div class="ruler" :class="{vertical:vertical}" role="presentation" aria-hidden="true">
  <span v-for="(tick,index) in ticks" :key="index" class="tick" :class="{major:tick.major}" :style="vertical?{top:tick.pos+'px'}:{left:tick.pos+'px'}">
   <em v-if="tick.major">{{tick.label}}</em>
  </span>
 </div>
</template>
<style scoped>
.ruler{position:relative;overflow:hidden;background:var(--c-panel);color:var(--c-muted);font-size:9px;line-height:1;user-select:none;flex:none}
.ruler:not(.vertical){border-bottom:1px solid var(--c-line)}
.ruler.vertical{border-right:1px solid var(--c-line)}
.tick{position:absolute;top:0;bottom:0;width:1px}
.tick::after{content:'';position:absolute;left:0;bottom:0;width:1px;height:5px;background:var(--c-line-strong)}
.tick.major::after{height:10px}
.tick em{position:absolute;top:1px;left:2px;font-style:normal;font-size:9px;color:var(--c-muted);white-space:nowrap}
.ruler.vertical .tick{top:auto;left:0;right:0;bottom:auto;width:auto;height:1px}
.ruler.vertical .tick::after{left:auto;right:0;top:0;bottom:auto;width:5px;height:1px}
.ruler.vertical .tick.major::after{width:10px}
.ruler.vertical .tick em{top:-2px;left:1px;transform-origin:top left;transform:rotate(-90deg) translateX(-100%)}
</style>
