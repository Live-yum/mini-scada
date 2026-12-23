<script setup lang="ts">
import WorkbenchHeader from '../../../components/ui/WorkbenchHeader.vue'
import { computed } from 'vue'
import SystemSettings from './SystemSettings.vue'
import { SETTINGS_SECTIONS, type SettingsSection } from '../systemSettingsState'

const props = withDefaults(defineProps<{ section?: SettingsSection }>(), { section: 'general' })

const allowed = new Set<string>(SETTINGS_SECTIONS)
const section = computed<SettingsSection>(() => allowed.has(props.section) ? props.section : 'general')

const meta: Record<SettingsSection, { title: string }> = {
  general: {
    title: '基础设置',
  },
  historian: {
    title: '历史数据库',
  },
  limits: {
    title: '采集与导入限制',
  },
  status: {
    title: '运行状态',
  },
  logs: {
    title: '日志',
  },
  backup: {
    title: '备份恢复',
  },
  security: {
    title: '管理员安全',
  },
}

const current = computed(() => meta[section.value])
</script>

<template>
  <div class="page settings-page" :class="[{ 'page-fixed': section === 'logs' }, 'settings-' + section]">
    <WorkbenchHeader>
      <h1>{{ current.title }}</h1>
    </WorkbenchHeader>
    <SystemSettings :section="section" />
  </div>
</template>

<style scoped>
/* 日志页使用固定工作区：审计表在面板内部滚动，导出/翻页始终可达。 */
.settings-logs.page-fixed :deep(.system-settings) { flex: 1; min-height: 0; }
.settings-logs.page-fixed :deep(.settings-section) { flex: 1; min-height: 0; display: flex; flex-direction: column; gap: 12px; }
.settings-logs.page-fixed :deep(.audit-log) { flex: 1; min-height: 0; display: flex; flex-direction: column; }
.settings-logs.page-fixed :deep(.audit-log .table-wrap) { flex: 1; min-height: 0; overflow: auto; }
@media(max-height:680px),(max-width:760px){
 .settings-logs.page-fixed{height:auto;overflow:visible;flex:none}
 .settings-logs.page-fixed :deep(.audit-log .table-wrap){flex:auto;max-height:55vh}
}
</style>