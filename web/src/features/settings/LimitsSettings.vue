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
            <p class="sub">只可调低、不可超过内置安全上限；保存后立即对新的导入请求生效，不会修改正在执行的导入任务。</p>
          </div>
          <span class="tag">设置版本 {{ saved.version }}</span>
        </div>
        <p v-if="readError" class="alert error" role="alert">{{ readError }}</p>
        <p v-if="messages.limits.error" class="alert error" role="alert">{{ messages.limits.error }}</p>
        <p v-if="messages.limits.notice" class="alert success">{{ messages.limits.notice }}</p>
        <form class="form-grid" @submit.prevent="saveImportLimits">
          <label>归档上限（MB）<input v-model.number="importForm.maxArchiveMB" type="number" min="1" max="50" required></label>
          <small v-if="!(importForm.maxArchiveMB>=1 && importForm.maxArchiveMB<=50)" role="alert">归档上限为 1–50 MB</small>
          <label>单 JSON 上限（MB）<input v-model.number="importForm.maxJsonMB" type="number" min="1" max="16" required></label><small v-if="!(importForm.maxJsonMB>=1 && importForm.maxJsonMB<=16)" role="alert">单 JSON 上限为 1–16 MB</small>
          <label>归档条目上限（条）<input v-model.number="importForm.maxEntries" type="number" min="100" max="10000" required></label><small v-if="!(importForm.maxEntries>=100 && importForm.maxEntries<=10000)" role="alert">请输入 100–10000 条</small>
          <div class="limits-actions">
            <button class="primary" :disabled="busy">{{ busy ? '保存中…' : '保存导入限制' }}</button>
          </div>
        </form>
        <p class="sub">校验规则：归档 1–50 MB、单 JSON 1–16 MB、条目 100–10000；超出范围或超过内置安全上限时由服务端拒绝并原样返回错误。</p>
      </section>

      <section class="panel">
        <div class="panel-head"><div><h2>有效值与生效方式</h2><p class="sub">未保存过时使用编译内置默认值；保存值持久化在配置库，重启后仍生效。</p></div></div>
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
        <dl class="kv settings-kv">
          <dt>生效时机</dt><dd>保存成功后立即对新的导入预览/提交请求生效；已在进行中的导入不受影响。</dd>
          <dt>持久化</dt><dd>写入配置库；重启后仍然生效。</dd>
          <dt>调高限制</dt><dd>不允许超过内置安全上限；超出时返回校验错误，不会静默截断。</dd>
        </dl>
      </section>
    </div>

    <section class="panel">
      <div class="panel-head">
        <div>
          <h2>采集限制</h2>
          <p class="sub">采集限制按连接配置：MQTT 连接的 maxPoints 与 maxMessagesPerSecond 在连接编辑中设置；系统级采集周期/采样频率限制当前没有独立配置接口。</p>
        </div>
        <router-link class="link-button" to="/connections">前往连接管理</router-link>
      </div>
      <p class="sub">以下为只读诊断计数（自本次进程启动），不是可配置项；系统级采集限制未实现，本页不展示伪配置项。</p>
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
