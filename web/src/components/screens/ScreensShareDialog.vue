<script setup lang="ts">
import { ref } from 'vue'
import type { Screen } from '../../features/screens/types'
import AppModal from '../ui/AppModal.vue'
import ScreensViewTokens from './ScreensViewTokens.vue'

defineProps<{ screen: Screen; blocked?: boolean; showPublishLink?: boolean }>()
const emit = defineEmits<{ dismiss: [] }>()
const writing = ref(false)
function dismiss() { if (!writing.value) emit('dismiss') }
</script>

<template>
 <AppModal :label="'免登录访问 · '+screen.name" size="large" @dismiss="dismiss">
  <div class="modal-card share-dialog">
   <header><strong :title="screen.name">{{screen.name}}</strong><button type="button" class="text-button" aria-label="关闭免登录访问" :disabled="writing" autofocus @click="dismiss">×</button></header>
   <ScreensViewTokens :key="screen.id+'-'+screen.version" :screen="screen" :blocked="blocked" @busy-change="writing=$event" />
   <footer v-if="showPublishLink&&!screen.publishedVersionId"><router-link class="primary link-button" :to="'/screens/'+screen.id+'/versions'">前往发布</router-link></footer>
  </div>
 </AppModal>
</template>

<style scoped>
.share-dialog{width:min(640px,100%);overflow:auto}
.share-dialog header{display:flex;align-items:center;justify-content:space-between;gap:8px}
.share-dialog strong{min-width:0;overflow:hidden;white-space:nowrap;text-overflow:ellipsis}
.share-dialog header button{font-size:20px}
.share-dialog :deep(.share-panel){min-height:0;flex:none;border:none;box-shadow:none;padding-inline:0}
</style>
