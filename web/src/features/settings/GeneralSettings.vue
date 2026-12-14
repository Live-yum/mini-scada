<script setup lang="ts">
import { Coin, SetUp, Monitor, Tickets, FolderOpened, Lock } from '@element-plus/icons-vue'
import { IMPORT_LIMIT_DEFAULTS, useSettingsState } from './systemSettingsState'
import { formatCount } from './format'
const { status, saved, importLimits, readError, refresh, loading } = useSettingsState()
const links = [
  ['historian', '历史数据库', '连接与保留策略', Coin],
  ['limits', '采集与导入限制', '采集限速与文件大小', SetUp],
  ['status', '运行状态', '磁盘、队列与连接事件', Monitor],
  ['logs', '日志', '查询与导出操作记录', Tickets],
  ['backup', '备份恢复', '创建备份与恢复数据', FolderOpened],
  ['security', '管理员安全', '密码与会话', Lock],
] as const
</script>
<template>
 <div class="settings-section">
  <section class="panel">
   <div class="panel-head"><h2>系统概览</h2><button class="outline" :disabled="loading" @click="refresh">刷新</button></div>
   <p v-if="readError" class="alert error" role="alert">{{readError}}</p>
   <div class="status-grid">
    <div class="status-card"><span>系统时间</span><strong>北京时间</strong><small>UTC+08:00</small></div>
    <div class="status-card"><span>历史保留天数</span><strong>{{status?saved.historyRetentionDays+' 天':'—'}}</strong></div>
    <div class="status-card"><span>归档大小上限</span><strong>{{status?(importLimits?.maxArchiveMB??IMPORT_LIMIT_DEFAULTS.maxArchiveMB)+' MB':'—'}}</strong></div>
    <div class="status-card"><span>归档条目上限</span><strong>{{status?formatCount(importLimits?.maxEntries??IMPORT_LIMIT_DEFAULTS.maxEntries)+' 条':'—'}}</strong></div>
   </div>
  </section>
  <section class="panel">
   <h2>常用设置</h2>
   <nav class="setting-links" aria-label="相关设置">
    <router-link v-for="[key,title,summary,icon] in links" :key="key" :to="'/settings/'+key">
     <component :is="icon" aria-hidden="true"/><div><strong>{{title}}</strong><span>{{summary}}</span></div>
    </router-link>
   </nav>
  </section>
 </div>
</template>
<style scoped>
.setting-links{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:12px}
.setting-links a{display:flex;align-items:center;gap:12px;border:1px solid var(--c-line);border-radius:4px;padding:16px;text-decoration:none;color:var(--c-text)}
.setting-links svg{width:22px;color:var(--c-primary);flex:none}
.setting-links a::after{content:"›";margin-left:auto;color:var(--c-muted);font-size:20px}
.setting-links span{display:block;font-size:12px;color:var(--c-muted);margin-top:4px}
.setting-links a:hover{background:var(--c-primary-soft);border-color:var(--c-accent)}
@container(max-width:820px){.setting-links{grid-template-columns:repeat(2,minmax(0,1fr))}}
@container(max-width:540px){.setting-links{grid-template-columns:1fr}}
</style>
