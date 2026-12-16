<script setup lang="ts">
import { IMPORT_LIMIT_DEFAULTS, useSettingsState } from './systemSettingsState'
import { formatCount } from './format'
const { status, readError, refresh, loading } = useSettingsState()
</script>
<template>
 <div class="settings-section">
  <section class="panel">
   <div class="panel-head"><h2>系统概览</h2><button class="outline" :disabled="loading" @click="refresh">刷新</button></div>
   <p v-if="readError" class="alert error" role="alert">{{readError}}<template v-if="status?.system">；下方为上次成功读取的配置。</template></p>
   <div class="status-grid">
    <div class="status-card"><span>系统时间</span><strong>北京时间</strong><small>UTC+08:00</small></div>
    <div class="status-card"><span>历史保留天数</span><strong>{{status?.system?status.system.settings.historyRetentionDays+' 天':'—'}}</strong></div>
    <div class="status-card"><span>归档大小上限</span><strong>{{status?.system?(status.system.settings.importLimits?.maxArchiveMB??IMPORT_LIMIT_DEFAULTS.maxArchiveMB)+' MB':'—'}}</strong></div>
    <div class="status-card"><span>归档条目上限</span><strong>{{status?.system?formatCount(status.system.settings.importLimits?.maxEntries??IMPORT_LIMIT_DEFAULTS.maxEntries)+' 条':'—'}}</strong></div>
   </div>
  </section>
 </div>
</template>
