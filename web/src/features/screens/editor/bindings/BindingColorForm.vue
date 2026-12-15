<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { COLOR_RANGE_LIMIT, colorBindingParams, colorQualities, previewColorBinding, type BindingColorOperator, type ColorBindingDraft, type ColorQuality } from './colorBindingDraft'
import type { ManualObject, ManualPoint } from './manualBindingValidation'

const draft=defineModel<ColorBindingDraft>({required:true})
const props=defineProps<{ op:BindingColorOperator; object:ManualObject|null|undefined; property:'fill'|'stroke'; point:(ManualPoint&{unit?:string})|undefined; disabled:boolean }>()
let rowId=1
const quality=ref<ColorQuality>('good'), numeric=ref<number|''>(42), boolean=ref(true)
const qualityLabels:Record<ColorQuality,string>={good:'良好',uncertain:'不确定',bad:'异常',stale:'过期',unknown:'未知'}
watch(()=>[props.op,props.point?.id],()=>{quality.value='good';numeric.value=42;boolean.value=true})
function addRange(){
 if(props.disabled||draft.value.ranges.length>=COLOR_RANGE_LIMIT)return
 const previous=draft.value.ranges.at(-1)?.max
 draft.value.ranges.push({id:++rowId,min:typeof previous==='number'?previous:'',max:'',color:'#b42318'})
}
function removeRange(id:number){
 if(props.disabled||draft.value.ranges.length<=1)return
 draft.value.ranges=draft.value.ranges.filter(range=>range.id!==id)
}
const result=computed(()=>{
 if(!props.object||!props.point)return {color:'',issue:'',error:''}
 try{
  return {...previewColorBinding({object:props.object,point:props.point,property:props.property,op:props.op,
   paramsJSON:JSON.stringify(colorBindingParams(props.op,draft.value))},
   quality.value,props.op==='enumColor'?boolean.value:numeric.value),error:''}
 }catch(e){return {color:'',issue:'',error:e instanceof Error?e.message:'颜色规则无效'}}
})
</script>

<template>
 <fieldset class="binding-color-form" :disabled="disabled">
  <legend>{{op==='rangeColor'?'阈值颜色':'布尔颜色'}}</legend>
  <template v-if="op==='rangeColor'">
   <span class="sub">下限 ≤ 数值 ＜ 上限<span v-if="point?.unit"> · {{point.unit}}</span></span>
   <div v-for="(row,index) in draft.ranges" :key="row.id" class="color-range-row range-fields">
    <label>下限<input v-model.number="row.min" type="number" step="any" :aria-label="'区间 '+(index+1)+' 下限'"></label>
    <label>上限<input v-model.number="row.max" type="number" step="any" :aria-label="'区间 '+(index+1)+' 上限'"></label>
    <label>颜色<input v-model="row.color" type="color" :aria-label="'区间 '+(index+1)+' 颜色'"></label>
    <button v-if="draft.ranges.length>1" type="button" class="outline" :aria-label="'删除区间 '+(index+1)" @click="removeRange(row.id)">×</button>
   </div>
   <button type="button" class="outline color-add" :disabled="draft.ranges.length>=COLOR_RANGE_LIMIT" @click="addRange">添加区间</button>
  </template>
  <div class="color-fallback">
   <label v-if="op==='rangeColor'">区间外颜色<input v-model="draft.defaultColor" type="color"></label>
   <template v-else>
    <label>真值颜色<input v-model="draft.trueColor" type="color"></label>
    <label>假值颜色<input v-model="draft.falseColor" type="color"></label>
   </template>
   <label>未知质量颜色<input v-model="draft.unknownColor" type="color"></label>
  </div>
  <details v-if="point" class="color-preview">
   <summary>模拟预览</summary>
   <div class="color-range-row">
    <label v-if="op==='rangeColor'">模拟数值<input v-model.number="numeric" type="number" step="any" :disabled="quality!=='good'"></label>
    <label v-else>模拟值<select aria-label="模拟值" v-model="boolean" :disabled="quality!=='good'"><option :value="true">真</option><option :value="false">假</option></select></label>
    <label>模拟质量<select aria-label="模拟质量" v-model="quality"><option v-for="item in colorQualities" :key="item" :value="item">{{qualityLabels[item]}}</option></select></label>
   </div>
   <output v-if="result.color" aria-label="模拟颜色"><span :style="{backgroundColor:result.color}" aria-hidden="true"></span>{{result.color}}</output>
   <p v-if="result.issue" class="sub">{{result.issue}}</p>
  </details>
  <p v-if="result.error" class="color-error" role="status">{{result.error}}</p>
 </fieldset>
</template>

<style scoped>
.binding-color-form,.color-preview{min-inline-size:0;display:grid;gap:6px}
.binding-color-form{border:1px solid var(--c-line);padding:7px;margin:4px 0}
.color-range-row,.color-fallback{display:flex;flex-wrap:wrap;gap:6px;align-items:end}
.color-range-row label,.color-fallback label{display:grid;flex:1 1 52px;min-inline-size:0;gap:4px;font-size:11px}
.color-range-row input,.color-fallback input,.color-range-row select{width:100%;min-inline-size:0;box-sizing:border-box}
.color-range-row input[type=color],.color-fallback input[type=color]{height:24px;padding:1px 2px}
.color-add{justify-self:start;padding:3px 6px}
.color-preview summary{cursor:pointer;margin-bottom:5px}
.color-preview output{display:flex;gap:6px;align-items:center;margin-top:6px}
.color-preview output span{width:13px;height:13px;border:1px solid var(--c-line);border-radius:2px}
.color-error,.color-preview p{margin:0;font-size:11px}
.color-error{color:var(--c-danger,var(--c-bad))}
.binding-color-form{padding:12px;gap:10px;background:var(--c-panel-2);border-radius:7px;border-color:var(--c-line)}
.binding-color-form legend{font-size:12px;font-weight:600;color:var(--c-text);padding:0 5px}
.binding-color-form .range-fields{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr) 42px auto;gap:6px}
.binding-color-form label{font-size:12px;color:var(--c-text-2)}
.binding-color-form input[type=color]{display:block;border:1px solid var(--c-line-strong);background:var(--c-panel);height:30px;min-height:30px;border-radius:5px;cursor:pointer;padding:4px}
.binding-color-form input[type=color]::-webkit-color-swatch-wrapper{padding:0}
.binding-color-form input[type=color]::-webkit-color-swatch{border:none;border-radius:3px}
.binding-color-form .range-fields button{padding:0;width:24px;height:30px}
.binding-color-form .color-add{width:100%;background:var(--c-panel);color:var(--c-primary);height:29px;border:1px dashed var(--c-line-strong);border-radius:5px}
.color-fallback{border-top:1px solid var(--c-line);padding-top:10px}
</style>
