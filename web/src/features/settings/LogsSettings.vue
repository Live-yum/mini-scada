<script setup lang="ts">
import AuditLog from '../../features/audit/components/AuditLog.vue'
</script>

<template>
  <div class="settings-section">
    <AuditLog />
    <p class="sub">连接状态事件（连接中/已连接/读取错误等）在 <router-link to="/settings/status">运行状态</router-link> 页的诊断区查看；本页仅展示管理操作审计。</p>
  </div>
</template>
