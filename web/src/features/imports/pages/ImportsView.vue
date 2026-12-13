<script setup lang="ts">
import Screens from '../../screens/pages/Screens.vue'
const props = defineProps<{ id?: string }>()
</script>

<template>
  <div class="page" style="min-height: 100%">
    <div class="page-head">
      <div>
        <h1>导入任务</h1>
        <p class="sub">历史四步流程（文件与模式 → 转换预览与诊断 → 候选定位与点位映射 → 逐画面提交）仍可用于处理遗留批次；阶段只是暂存，提交后仍需人工检查并发布。</p>
      </div>
      <div class="page-head-actions">
        <router-link class="outline link-button" to="/screens">画面管理</router-link>
      </div>
    </div>
    <Screens section="import" :batch-id="props.id" />
  </div>
</template>
