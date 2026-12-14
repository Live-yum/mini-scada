<script setup lang="ts">
import { useSettingsState } from './systemSettingsState'
import { formatCount } from './format'

const { importForm, importLimits, saved, status, readError, busy, messages, saveImportLimits } = useSettingsState()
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
          <span class="tag">设置版本 {{ saved.version }}</span>
        </div>
        <p v-if="readError" class="alert error" role="alert">{{ readError }}</p>
        <p v-if="messages.limits.error" class="alert error" role="alert">{{ messages.limits.error }}</p>
        <p v-if="messages.limits.notice" class="visually-hidden">{{ messages.limits.notice }}</p>
        <form class="form-grid" @submit.prevent="saveImportLimits">
          <label>归档上限（MB）<input v-model.number="importForm.maxArchiveMB" type="number" min="1" max="50" required></label>
          <small v-if="!(importForm.maxArchiveMB>=1 && importForm.maxArchiveMB<=50)" role="alert">归档上限为 1–50 MB</small>
          <label>单 JSON 上限（MB）<input v-model.number="importForm.maxJsonMB" type="number" min="1" max="16" required></label><small v-if="!(importForm.maxJsonMB>=1 && importForm.maxJsonMB<=16)" role="alert">单 JSON 上限为 1–16 MB</small>
          <label>归档条目上限（条）<input v-model.number="importForm.maxEntries" type="number" min="100" max="10000" required></label><small v-if="!(importForm.maxEntries>=100 && importForm.maxEntries<=10000)" role="alert">请输入 100–10000 条</small>
          <div class="limits-actions">
            <button class="primary" :disabled="busy">{{ busy ? '保存中…' : '保存导入限制' }}</button>
          </div>
        </form>

      </section>

      <section class="panel">
        <div class="panel-head"><div><h2>当前限制</h2></div></div>
        <div class="table-wrap">
          <table>
            <thead><tr><th>项目</th><th>单位</th><th>内置安全上限</th><th>已保存值</th></tr></thead>
            <tbody>
              <tr><td>归档上限</td><td>MB</td><td>50</td><td>{{ importLimits ? importLimits.maxArchiveMB + ' MB' : '未保存（使用默认 50 MB）' }}</td></tr>
              <tr><td>单 JSON 上限</td><td>MB</td><td>16</td><td>{{ importLimits ? importLimits.maxJsonMB + ' MB' : '未保存（使用默认 16 MB）' }}</td></tr>
              <tr><td>归档条目上限</td><td>条</td><td>10000</td><td>{{ importLimits ? formatCount(importLimits.maxEntries) + ' 条' : '未保存（使用默认 10000 条）' }}</td></tr>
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
.limits-actions { display: flex; align-items: flex-end; }
.settings-kv { margin-top: 12px; }
</style>
