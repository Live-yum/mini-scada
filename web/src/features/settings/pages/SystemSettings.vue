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
</style>