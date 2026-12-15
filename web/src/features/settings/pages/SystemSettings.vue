<script setup lang="ts">
// 兼容入口：section 为空/all 时按原状渲染全部分区；分页路由只渲染当前分区。
import { computed, provide, watch } from 'vue'
import { createSettingsState, settingsStateKey, type SettingsSection } from '../systemSettingsState'
import GeneralSettings from '../GeneralSettings.vue'
import HistorianSettings from '../HistorianSettings.vue'
import LimitsSettings from '../LimitsSettings.vue'
import StatusSettings from '../StatusSettings.vue'
import LogsSettings from '../LogsSettings.vue'
import BackupSettings from '../BackupSettings.vue'
import SecuritySettings from '../SecuritySettings.vue'

const props = withDefaults(defineProps<{ section?: SettingsSection | 'all' }>(), { section: 'all' })

const needsStatus = computed(() => props.section === 'all' || ['general', 'historian', 'limits', 'status'].includes(props.section))
const state = createSettingsState({ autoRefresh: needsStatus.value })
provide(settingsStateKey, state)
watch(needsStatus, enabled => state.setAutoRefresh(enabled))
// 切换分区时清掉上一个分区遗留的保存提示，避免返回时误读为本次操作结果。
watch(() => props.section, value => { if (value !== 'all') state.clearMessage(value) })

const show = (section: SettingsSection) => props.section === 'all' || props.section === section
</script>

<template>
  <div class="system-settings" :class="{ page: section === 'all' }">
    <GeneralSettings v-if="show('general')" />
    <HistorianSettings v-if="show('historian')" />
    <LimitsSettings v-if="show('limits')" />
    <StatusSettings v-if="show('status')" />
    <LogsSettings v-if="show('logs')" />
    <BackupSettings v-if="show('backup')" />
    <SecuritySettings v-if="show('security')" />
  </div>
</template>

<style scoped>
.system-settings { display: flex; flex-direction: column; gap: 12px; min-height: 0; }
.system-settings.page { min-height: 100%; }

.system-settings{container-type:inline-size;min-width:0}
.system-settings :deep(.settings-section){display:flex;flex-direction:column;gap:16px;min-width:0}
.system-settings :deep(.settings-grid){display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:16px;align-items:stretch}
.system-settings :deep(.settings-section .panel){display:flex;flex-direction:column;gap:16px;min-width:0;margin:0;padding:20px;border-radius:6px}
.system-settings :deep(.panel > :is(h2,p,form,dl,.panel-head,.status-grid,.quick,.table-wrap,.inline-form)){margin:0}
.system-settings :deep(.panel-head){align-items:center;flex-wrap:wrap;gap:12px}
.system-settings :deep(.panel h2){font-weight:600;font-size:15px;line-height:24px;margin:0}
.system-settings :deep(.panel-head .sub){margin:4px 0 0}
.system-settings :deep(.sub){font-size:13px;line-height:20px}
.system-settings :deep(.panel-tools),.system-settings :deep(.quick){flex-wrap:wrap;gap:8px}
.system-settings :deep(.kv){gap:12px 20px;grid-template-columns:fit-content(40%) minmax(0,1fr);font-size:13px;line-height:20px}
.system-settings :deep(.form-grid){grid-template-columns:repeat(2,minmax(0,1fr));gap:12px}
.system-settings :deep(.form-grid :is(.quick,.span-2)){grid-column:1/-1;margin:0}
.system-settings :deep(.form-grid label){gap:6px;font-size:13px;min-width:0}
.system-settings :deep(.form-grid input){width:100%;min-width:0}
.system-settings :deep(.status-grid){gap:12px;grid-template-columns:repeat(auto-fit,minmax(min(168px,100%),1fr))}
.system-settings :deep(.status-card){border:none;background:var(--c-panel-2);gap:6px;padding:14px 16px;border-radius:4px}
.system-settings :deep(.status-card span){font-size:13px;color:var(--c-text-2)}
.system-settings :deep(.status-card strong){font-size:17px;line-height:24px;font-variant-numeric:tabular-nums}
.system-settings :deep(.table-wrap){max-width:100%;overflow:auto}
.system-settings :deep(.panel :is(td,th)){padding:10px 12px}
@container(min-width:720px){
 .system-settings :deep(.queue-grid){grid-template-columns:repeat(5,minmax(0,1fr))}
}
@container(max-width:920px){
 .system-settings :deep(.settings-grid){grid-template-columns:minmax(0,1fr)}
 .system-settings :deep(.settings-section .panel){padding:16px;gap:12px}
}
@container(max-width:500px){
 .system-settings :deep(.form-grid){grid-template-columns:minmax(0,1fr)}
 .system-settings :deep(.status-grid){grid-template-columns:repeat(2,minmax(0,1fr))}
}
</style>