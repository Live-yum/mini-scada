<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import AppModal from '../ui/AppModal.vue'
import { orderPublishFindings, publishFindingLabel, publishFindingPriority, type SavedDraftCheck } from '../../features/screens/publishChecks'

const props = defineProps<{ result: SavedDraftCheck }>()
const emit = defineEmits<{ dismiss: []; locate: [id: string] }>()
const filter = ref(''), page = ref(1)
const pageSize = 20
const ordered = computed(() => orderPublishFindings(props.result.warnings))
const routineCount = computed(() => ordered.value.reduce((total, item) => total + Number(publishFindingPriority(item.code) === 'routine'), 0))
const groups = computed(() => {
  const counts = new Map<string, number>()
  for (const item of ordered.value) counts.set(item.code, (counts.get(item.code) ?? 0) + 1)
  return [...counts].map(([code, count]) => ({ code, count, label: publishFindingLabel(code) }))
})
const filtered = computed(() => filter.value ? ordered.value.filter(item => item.code === filter.value) : ordered.value)
const pageCount = computed(() => Math.max(1, Math.ceil(filtered.value.length / pageSize)))
const rows = computed(() => filtered.value.slice((page.value - 1) * pageSize, page.value * pageSize))
watch(filter, () => { page.value = 1 }, { flush: 'sync' })
</script>

<template>
 <AppModal label="发布检查" size="large" @dismiss="emit('dismiss')">
  <section class="modal-card publish-check">
   <header><div><h2>发布检查</h2><span class="sub">{{result.name}} · 草稿 v{{result.screenVersion}}</span></div>
    <button type="button" class="text-button" autofocus aria-label="关闭发布检查" @click="emit('dismiss')">×</button></header>
   <div class="modal-body">
    <p v-if="!result.warnings.length" role="status">已保存的草稿通过检查。尚未发布。</p>
    <template v-else>
     <p v-if="routineCount" class="summary">待复核 {{result.warnings.length - routineCount}} 项 · 未绑定 {{routineCount}} 项</p>
     <label class="filter">警告类型<select v-model="filter" aria-label="警告类型">
      <option value="">全部（{{result.warnings.length}}）</option>
      <option v-for="item in groups" :key="item.code" :value="item.code">{{item.label}}（{{item.count}}）</option>
     </select></label>
     <ul class="findings" aria-label="发布检查结果">
      <li v-for="(item,index) in rows" :key="index">
       <strong>{{publishFindingLabel(item.code)}}</strong>
       <span>{{item.message}}</span>
       <small v-if="item.objectId || item.pointId">{{item.objectId ? '图元 '+item.objectId : ''}}{{item.objectId && item.pointId ? ' · ' : ''}}{{item.pointId ? '测点 '+item.pointId : ''}}</small>
       <button v-if="item.objectId" type="button" class="text-button" :aria-label="'定位图元 '+item.objectId" @click="emit('locate', item.objectId)">定位图元</button>
      </li>
     </ul>
     <nav v-if="pageCount>1" aria-label="发布检查分页">
      <button class="outline" type="button" :disabled="page<=1" @click="page--">上一页</button>
      <span>{{page}} / {{pageCount}}</span>
      <button class="outline" type="button" :disabled="page>=pageCount" @click="page++">下一页</button>
     </nav>
    </template>
   </div>
  </section>
 </AppModal>
</template>

<style scoped>
.publish-check{width:min(660px,calc(100vw - 30px));max-height:calc(100dvh - 30px);display:flex;flex-direction:column}
.publish-check header{display:flex;align-items:flex-start;justify-content:space-between;gap:12px}
.publish-check header h2{margin:0 0 4px}
.publish-check .modal-body{overflow:auto;min-height:0}
.summary{margin:0 0 8px;color:var(--c-text-2)}
.filter,nav{display:flex;align-items:center;gap:8px}
nav{justify-content:flex-end}
.findings{padding:0;list-style:none;margin:8px 0 12px}
.findings li{display:grid;grid-template-columns:1fr auto;gap:3px 8px;padding:9px 0;border-bottom:1px solid var(--c-line);overflow-wrap:anywhere}
.findings li span,.findings li small{grid-column:1}
.findings li small{color:var(--c-text-2)}
.findings li button{grid-column:2;grid-row:1/span 3;align-self:center}
</style>
