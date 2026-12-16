<script setup lang="ts">
import {computed, nextTick, ref, watch} from 'vue'
import AppModal from '../../../components/ui/AppModal.vue'

const props=defineProps<{
 title:string
 submitLabel:string
 initialName?:string
 initialDescription?:string
 busy:boolean
 error?:string
 uncertain?:boolean
 returnFocus?:HTMLElement|null
}>()
const emit=defineEmits<{dismiss:[];submit:[value:{name:string;description:string}]}>()
const name=ref(props.initialName??''), description=ref(props.initialDescription??'')
const nameField=ref<HTMLInputElement|null>(null), pending=ref<HTMLElement|null>(null)
const nameLength=computed(()=>Array.from(name.value.trim()).length)
const descriptionLength=computed(()=>Array.from(description.value.trim()).length)
const valid=computed(()=>nameLength.value>0&&nameLength.value<=20&&descriptionLength.value<=200)
function dismiss(){if(!props.busy)emit('dismiss')}
function submit(){
 if(props.busy||props.uncertain||!valid.value)return
 emit('submit',{name:name.value.trim(),description:description.value.trim()})
}
watch(()=>props.busy,busy=>{
 if(typeof document==='undefined')return
 const wasPending=pending.value===document.activeElement
 void nextTick(()=>{
  if(busy&&props.busy) pending.value?.focus({preventScroll:true})
  else if(!busy&&!props.busy&&(wasPending||document.activeElement===document.body)) nameField.value?.focus({preventScroll:true})
 })
})
</script>

<template>
 <AppModal :label="title" size="medium" :return-focus="returnFocus" @dismiss="dismiss">
  <form class="modal-card trend-group-dialog" :aria-busy="busy" @submit.prevent="submit">
   <header>
    <h2>{{title}}</h2><button type="button" class="text-button" :aria-label="'关闭'+title" :disabled="busy" @click="dismiss">×</button>
   </header>
   <div class="trend-dialog-body">
    <label><span>趋势组名称</span><input ref="nameField" v-model="name" aria-label="趋势组名称" maxlength="40" required autofocus :disabled="busy">
      <small>{{nameLength}} / 20</small></label>
    <label><span>描述</span><textarea v-model="description" aria-label="趋势组描述" maxlength="400" rows="3" :disabled="busy"></textarea>
      <small>{{descriptionLength}} / 200</small></label>
    <p v-if="busy" ref="pending" tabindex="-1" role="status">正在提交，结果确认后可关闭。</p>
    <p v-if="error" class="alert error" role="alert">{{error}}</p>
   </div>
   <footer>
    <button type="button" class="outline" :disabled="busy" @click="dismiss">取消</button>
    <button type="submit" class="primary" :disabled="busy||uncertain||!valid">{{submitLabel}}</button>
   </footer>
  </form>
 </AppModal>
</template>

<style scoped>
.trend-group-dialog { min-width:0; }
.trend-dialog-body { display:grid; gap:12px; min-height:0; overflow:auto; padding:14px 18px; }
.trend-dialog-body label { display:grid; gap:4px; min-width:0; }
.trend-dialog-body :is(input,textarea) { min-width:0; width:100%; }
.trend-dialog-body small { justify-self:end; color:var(--c-text-2); }
.trend-dialog-body p { margin:0; overflow-wrap:anywhere; }
.trend-group-dialog footer { flex-wrap:wrap; flex:none; }
.trend-group-dialog header { flex:none; }
</style>
