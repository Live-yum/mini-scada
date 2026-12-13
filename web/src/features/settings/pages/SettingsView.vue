<script setup lang="ts">
import { computed } from 'vue'
import SystemSettings from './SystemSettings.vue'
import { SETTINGS_SECTIONS, type SettingsSection } from '../systemSettingsState'

const props = withDefaults(defineProps<{ section?: SettingsSection }>(), { section: 'general' })

const allowed = new Set<string>(SETTINGS_SECTIONS)
const section = computed<SettingsSection>(() => allowed.has(props.section) ? props.section : 'general')

const meta: Record<SettingsSection, { title: string; sub: string }> = {
  general: {
    title: '基础设置',
    sub: '时区与允许修改的基础配置；保存结果和校验错误在表单内明确显示。历史保留天数在“历史数据库”页。',
  },
  historian: {
    title: '历史数据库',
    sub: 'IoTDB 连接测试、凭据只写不回显、保留策略与当前健康状态；设置保存后立即应用，清除连接需重启回落环境变量。',
  },
  limits: {
    title: '采集与导入限制',
    sub: '导入上限的有效值、单位、校验与生效方式；系统级采集限制没有独立配置接口，此处不展示伪配置项。',
  },
  status: {
    title: '运行状态',
    sub: '磁盘、历史队列、TTL、资源回收与连接事件等只读诊断；每 15 秒自动刷新，不提供修改操作。',
  },
  logs: {
    title: '日志',
    sub: '管理操作审计记录（最多最近 10,000 条），支持游标翻页与导出 CSV；连接状态事件在运行状态页。',
  },
  backup: {
    title: '备份恢复',
    sub: '基于现有 /backups API 创建、查看进度、下载与恢复到新目录；未实现能力和恢复限制会明确标注。',
  },
  security: {
    title: '管理员安全',
    sub: '修改管理员密码；成功后服务端使所有会话失效，需要重新登录。不新增多用户或角色体系。',
  },
}

const current = computed(() => meta[section.value])
</script>

<template>
  <div class="page settings-page" :class="[{ 'page-fixed': section === 'logs' }, 'settings-' + section]">
    <div class="page-head">
      <div>
        <h1>{{ current.title }}</h1>
      </div>
    </div>
    <SystemSettings :section="section" />
  </div>
</template>

<style scoped>
/* 日志页使用固定工作区：审计表在面板内部滚动，导出/翻页始终可达。 */
.settings-logs.page-fixed :deep(.system-settings) { flex: 1; min-height: 0; }
.settings-logs.page-fixed :deep(.settings-section) { flex: 1; min-height: 0; display: flex; flex-direction: column; gap: 8px; }
.settings-logs.page-fixed :deep(.audit-log) { flex: 1; min-height: 0; display: flex; flex-direction: column; }
.settings-logs.page-fixed :deep(.audit-log .table-wrap) { flex: 1; min-height: 0; overflow: auto; }
</style>