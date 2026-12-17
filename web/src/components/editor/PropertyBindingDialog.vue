<script setup lang="ts">
import {useId} from 'vue'
import type {Point} from '../../shared/api/client'
import AppModal from '../ui/AppModal.vue'
import ManualBinding from '../../features/screens/editor/bindings/ManualBinding.vue'
import type {AnimationProperty} from '../../features/screens/editor/bindings/manualBindingValidation'

export type EditableProperty=AnimationProperty|'text'|'fill'|'stroke'|'visible'|'x'|'y'|'width'|'height'
defineProps<{editing:EditableProperty;objectId:string;scene:unknown;disabled:boolean;initialPoint?:Point;initialOperator?:string}>()
const footerId='binding-footer-'+useId()
const emit=defineEmits<{apply:[bindings:unknown[]];cancel:[]}>()
</script>
<template>
  <Teleport to="body">
    <AppModal label="数据绑定" size="large" retry-focus-after-layout @dismiss="emit('cancel')">
      <div class="modal-card property-dialog" @keydown.stop>
        <header><h2>数据绑定</h2><button type="button" class="text-button" aria-label="关闭数据绑定" autofocus @click="emit('cancel')">×</button></header>
        <div class="binding-body">
          <div class="source"><span>数据来源</span><strong>单测点值</strong></div>
          <ManualBinding local :key="objectId+editing" screen-id="" :expected-version="0" :scene="scene" :disabled="disabled" :preset-object-id="objectId" :preset-property="editing" :initial-point="initialPoint" :initial-operator="initialOperator" :footer-id="footerId" @cancel="emit('cancel')" @apply="emit('apply',$event)"/>
        </div>
        <footer :id="footerId" class="binding-footer"></footer>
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
.source{display:flex;align-items:center;justify-content:space-between;gap:10px;margin:4px 0 16px;padding:8px 12px;background:var(--c-panel-2);border:1px solid var(--c-line);border-radius:var(--radius)}
.property-dialog>.binding-footer{flex:none;display:block;padding:12px 16px}
@media(max-width:480px){.property-dialog>.binding-footer,.property-dialog>header,.binding-body{padding-inline:10px}}
.binding-body :deep(.preset-binding){gap:16px;grid-template-columns:minmax(0,1fr)}
</style>
