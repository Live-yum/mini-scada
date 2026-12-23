<script setup lang="ts">
import WorkbenchHeader from '../../../components/ui/WorkbenchHeader.vue'
import {computed,onBeforeUnmount,onMounted,ref} from 'vue'
import {onBeforeRouteLeave,onBeforeRouteUpdate,useRoute} from 'vue-router'
import PointImport from '../components/PointImport.vue'
import {channelReturn,channelReturnLink} from '../../connections/connectionWorkspace'

const route=useRoute()
const committing=ref(false)
const canLeave=()=>!committing.value
onBeforeRouteLeave(canLeave)
onBeforeRouteUpdate(canLeave)
function preventSyncExit(event:BeforeUnloadEvent){
  if(!committing.value)return
  event.preventDefault();event.returnValue=''
}
onMounted(()=>window.addEventListener('beforeunload',preventSyncExit))
onBeforeUnmount(()=>window.removeEventListener('beforeunload',preventSyncExit))
const context=computed(()=>channelReturn(route.query))
const returnTo=computed(()=>context.value?.id?channelReturnLink(context.value):{path:'/points'})
</script>

<template>
  <div class="page">
    <WorkbenchHeader>
      <h1>点表导入</h1>
      <p class="sub">预检不创建测点。只有确认提交才会写入配置，不向设备写数据。</p>
      <template #actions>
        <span v-if="committing" class="sub">提交完成后可返回</span>
        <router-link v-else class="outline link-button" :to="returnTo">{{ context?.id?'返回通道点位':'返回测点管理' }}</router-link>
      </template>
    </WorkbenchHeader>
    <PointImport @committing="committing=$event" />
    <details class="panel">
      <summary>查看格式与安全限制</summary>
      <ul class="sub">
        <li>标准模板无需设置周期单位或寄存器基准。只有兼容模板使用这些选项。</li>
        <li>XLSX 中的公式、宏与外部链接会被拒绝；公式防护前缀不会自动去除。</li>
        <li>未提交的预检不会进入测点列表；当前没有历史导入记录列表。</li>
      </ul>
    </details>
  </div>
</template>
