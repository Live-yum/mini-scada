<script setup lang="ts">
import AppModal from '../ui/AppModal.vue'
import ManualBinding from '../../features/screens/editor/bindings/ManualBinding.vue'
import type {AnimationProperty} from '../../features/screens/editor/bindings/manualBindingValidation'

export type EditableProperty=AnimationProperty|'text'|'fill'|'stroke'|'visible'|'x'|'y'|'width'|'height'
defineProps<{editing:EditableProperty;objectId:string;scene:unknown;disabled:boolean}>()
const emit=defineEmits<{apply:[bindings:unknown[]];cancel:[]}>()
</script>
<template>
  <Teleport to="body">
    <AppModal label="数据绑定" @dismiss="emit('cancel')">
      <div class="modal-card property-dialog" @keydown.stop>
        <header><h2>数据绑定</h2><button type="button" class="text-button" aria-label="关闭数据绑定" @click="emit('cancel')">×</button></header>
        <div class="binding-body">
          <label class="source">数据来源<select><option>单测点值</option></select></label>
          <ManualBinding local :key="objectId+editing" screen-id="" :expected-version="0" :scene="scene" :disabled="disabled" :preset-object-id="objectId" :preset-property="editing" @cancel="emit('cancel')" @apply="emit('apply',$event)"/>
        </div>
      </div>
    </AppModal>
  </Teleport>
</template>
<style scoped>
.modal-card.property-dialog{width:min(1000px,100%);max-height:100%;color:var(--c-text-2);text-align:left;border-radius:2px;font:14px/1.5 "Microsoft YaHei",sans-serif}
.property-dialog>header{padding:14px 16px;border:0}
.property-dialog header h2{font:18px/26px "Microsoft YaHei",sans-serif;color:var(--c-text)}
.property-dialog header button{color:var(--c-muted);font-size:18px;padding:0 4px}
.binding-body{overflow:auto;min-height:0;padding:4px 16px 16px;scrollbar-width:thin}
.source{display:grid;gap:10px;margin-bottom:18px}
.source select{height:32px;border:1px solid var(--c-line);border-radius:2px;color:var(--c-text-2);font:inherit;width:100%}
.binding-body :deep(.preset-binding){gap:16px;grid-template-columns:minmax(0,1fr)}
</style>
