<script setup lang="ts">
import AuditLog from '../../features/audit/components/AuditLog.vue'
</script>

<template>
  <div class="settings-section">
    <AuditLog />
    <p class="sub">查看连接事件请前往 <router-link to="/settings/status">运行状态</router-link>。</p>
  </div>
</template>
