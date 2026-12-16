<script setup lang="ts">
import { computed } from 'vue'
import { useSettingsState } from './systemSettingsState'
import { formatCount } from './format'

const { importForm, status, readError, configReady, configurationWarning, reloadConfiguration, loading, busy, messages, saveImportLimits } = useSettingsState()
const importLimits = computed(() => status.value?.system?.settings.importLimits ?? null)
const limits = [
  {key:'maxArchiveMB',label:'归档上限（MB）',min:1,max:50,error:'归档上限为 1–50 MB'},
  {key:'maxJsonMB',label:'单 JSON 上限（MB）',min:1,max:16,error:'单 JSON 上限为 1–16 MB'},
  {key:'maxEntries',label:'归档条目上限（条）',min:100,max:10000,error:'请输入 100–10000 条'},
] as const
const fields = computed(() => limits.map(field => {
  const value = importForm[field.key]
  return {...field, invalid: !Number.isInteger(value) || value < field.min || value > field.max}
}))
</script>

<template>
  <div class="settings-section">
    <div class="settings-grid">
      <section class="panel">
        <div class="panel-head">
          <div>
            <h2>导入上限</h2>
            <p class="sub">保存后对新导入任务生效。</p>
          </div>
          <span v-if="status?.system" class="tag">设置版本 {{ status.system.version }}</span>
        </div>
        <p v-if="readError" class="alert error" role="alert">{{ readError }}</p>
        <div v-if="configurationWarning" class="alert warning" role="status">
          <p>{{ configurationWarning }}</p>
          <button type="button" class="outline" :disabled="busy || loading || !!readError" @click="reloadConfiguration">重载配置并放弃未保存修改</button>
        </div>
        <p v-if="messages.limits.error" class="alert error" role="alert">{{ messages.limits.error }}</p>
        <div class="save-status" role="status">
          <p v-if="messages.limits.notice" class="alert success">{{ messages.limits.notice }}</p>
        </div>
        <form class="form-grid" @submit.prevent="saveImportLimits">
          <div v-for="field in fields" :key="field.key" class="limit-field">
            <label>{{ field.label }}<input v-model.number="importForm[field.key]" :disabled="busy || !configReady" type="number" :min="field.min" :max="field.max" step="1"
              :aria-invalid="field.invalid || undefined" :aria-describedby="'import-limit-'+field.key" required></label>
            <small :id="'import-limit-'+field.key" class="limit-error" aria-live="polite">{{ field.invalid ? field.error : '' }}</small>
          </div>
          <div class="limits-actions">
            <button class="primary" :disabled="busy || !configReady || !!configurationWarning">{{ busy ? '保存中…' : '保存导入限制' }}</button>
          </div>
        </form>

      </section>

      <section class="panel">
        <div class="panel-head"><div><h2>当前限制</h2></div></div>
        <div class="table-wrap">
          <table>
            <thead><tr><th>项目</th><th>单位</th><th>内置安全上限</th><th>已保存值</th></tr></thead>
            <tbody>
              <tr><td>归档上限</td><td>MB</td><td>50</td><td>{{ importLimits ? importLimits.maxArchiveMB + ' MB' : status?.system ? '未保存（使用默认 50 MB）' : '—' }}</td></tr>
              <tr><td>单 JSON 上限</td><td>MB</td><td>16</td><td>{{ importLimits ? importLimits.maxJsonMB + ' MB' : status?.system ? '未保存（使用默认 16 MB）' : '—' }}</td></tr>
              <tr><td>归档条目上限</td><td>条</td><td>10000</td><td>{{ importLimits ? formatCount(importLimits.maxEntries) + ' 条' : status?.system ? '未保存（使用默认 10000 条）' : '—' }}</td></tr>
            </tbody>
          </table>
        </div>
      </section>
    </div>

    <section class="panel">
      <div class="panel-head">
        <div>
          <h2>采集限制</h2>
          <p class="sub">在连接管理中设置 MQTT 点位上限和消息速率。</p>
        </div>
        <router-link class="link-button" to="/connections">前往连接管理</router-link>
      </div>

      <div class="status-grid">
        <div class="status-card"><span>MQTT 限速丢弃（本次进程）</span><strong>{{ status?.mqtt ? formatCount(status.mqtt.rateDropped) : '—' }}</strong><small>{{ status?.mqtt ? '超过连接限速后的丢弃计数' : '未启用 MQTT 采集器或无诊断数据' }}</small></div>
        <div class="status-card"><span>MQTT 超限连接（本次进程）</span><strong>{{ status?.mqtt ? formatCount(status.mqtt.pointsOverLimit) : '—' }}</strong><small>{{ status?.mqtt ? '建点超过连接 maxPoints 的计数' : '未启用 MQTT 采集器或无诊断数据' }}</small></div>
      </div>
    </section>
  </div>
</template>

<style scoped>
.settings-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(380px, 1fr)); gap: 12px; align-items: start; }
.save-status:empty { position:absolute; }
.limit-field { display:grid; align-self:start; gap:3px; min-width:0; }
.limit-error { min-height:1.45em; color:var(--status-invalid-ink,var(--c-bad)); font-size:12px; line-height:1.45; }
.limits-actions { grid-column:1/-1; display:flex; justify-content:flex-start; }
.settings-kv { margin-top: 12px; }
</style>
