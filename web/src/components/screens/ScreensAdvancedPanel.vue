<script setup lang="ts">
import type { Screen } from '../../features/screens/types'
import SceneNavigationEditor from '../../features/screens/editor/components/SceneNavigationEditor.vue'
import AppModal from '../ui/AppModal.vue'

const props=defineProps<{selected:Screen;draftPreview:unknown;screens:Screen[];busy:boolean;versionStale:boolean;jsonDirty:boolean;editorPending:boolean;presetObjectId:string}>()
const emit=defineEmits<{change:[scene:unknown,appliedInput:string];close:[]}>()
function dismiss(){if(!props.busy)emit('close')}
</script>
<template>
 <Teleport to="body">
  <AppModal label="画面配置" size="large" @dismiss="dismiss">
   <section class="modal-card screen-settings">
    <header><h2>画面配置</h2><button type="button" class="text-button" :disabled="busy" aria-label="关闭画面配置" autofocus @click="dismiss">×</button></header>
    <div class="modal-body">
     <SceneNavigationEditor :key="selected.id" :scene="draftPreview" :screens="screens" :preset-object-id="presetObjectId" :disabled="busy||versionStale||jsonDirty||editorPending" @change="emit('change',$event,'')"/>
    </div>
    <footer><button type="button" class="outline" :disabled="busy" @click="dismiss">完成</button></footer>
   </section>
  </AppModal>
 </Teleport>
</template>
<style scoped>
.screen-settings{max-height:100%;min-width:0}
.screen-settings>.modal-body{min-height:0;overflow:auto}
</style>
