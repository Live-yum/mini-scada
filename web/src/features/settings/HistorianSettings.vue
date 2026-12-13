<script setup lang="ts">
import { computed } from 'vue'
import { useSettingsState } from './systemSettingsState'
import { formatBytes, formatCount, formatDate, formatDurationDays } from './format'

const {
  status, saved, historianForm, iotdbForm,
  loading, readError, updatedAt, busy, dependencyBusy, dependencyStatus,
  messages, refresh, saveRetention, saveIoTDB, clearIoTDB, testDependency,
} = useSettingsState()

const runtime = computed(() => status.value?.iotdb ?? null)
const sourceText: Record<string, string> = {
  runtime: '当前运行时生效',
  saved: '已保存（尚未应用，需重启或热切换）',
  environment: '环境变量配置',
  none: '未配置',
}
const historyText: Record<string, string> = {
  available: '可连接',
  unavailable: '不可用',
  unconfigured: '未配置',
  checking: '探测进行中',
}
const ttlText: Record<string, string> = {
  matching: '与配置一致',
  custom: '与配置不同',
  unconfigured: '未显式配置',
  unavailable: '无法读取',
}
const writeFailureText: Record<string, string> = {
  queue_read: '读取本地队列失败',
  sink_write: '写入历史库失败',
  queue_ack: '确认本地队列失败',
  other: '写入流程失败',
}
const runtimeEndpoint = computed(() => {
  const value = runtime.value
  if (!value || !value.configured) return '未配置'
  return `${value.host ?? '—'}:${value.port ?? '—'}`
})
const ttl = computed(() => status.value?.ttl ?? null)
</script>

<template>
  <div class="settings-section">
    <p v-if="readError" class="alert error" role="alert">{{ readError }}<template v-if="status">；下方仍为上次成功读取的状态。</template></p>
    <p v-if="messages.historian.error" class="alert error" role="alert">{{ messages.historian.error }}</p>
    <p v-if="messages.historian.notice" class="alert success">{{ messages.historian.notice }}</p>

    <div class="settings-grid">
      <section class="panel">
        <div class="panel-head">
          <div><h2>当前连接与健康状态</h2><p class="sub">来自 GET /settings 的只读运行时快照；不包含密码或连接串细节。</p></div>
          <button class="outline" :disabled="loading" @click="refresh">{{ loading ? '读取中…' : '刷新状态' }}</button>
        </div>
        <dl class="kv settings-kv">
          <dt>历史数据库</dt><dd>{{ historyText[status?.history.status ?? ''] ?? '未知' }}<span class="muted">（查询/写入健康探测）</span></dd>
          <dt>运行时连接</dt><dd>{{ runtimeEndpoint }}</dd>
          <dt>配置来源</dt><dd>{{ sourceText[runtime?.source ?? 'none'] ?? '未知' }}</dd>
          <dt>运行时用户</dt><dd>{{ runtime?.configured ? (runtime.username || '—') : '—' }}</dd>
          <dt>运行时密码</dt><dd>{{ runtime?.configured ? (runtime.hasPassword ? '已加载' : '缺失') : '—' }}</dd>
          <dt>已保存连接</dt><dd>{{ saved.iotdb ? `${saved.iotdb.host}:${saved.iotdb.port} · 用户 ${saved.iotdb.username} · 密码${saved.iotdb.hasPassword ? '已保存' : '缺失'}` : '尚未保存 IoTDB 连接' }}</dd>
          <dt>上次读取</dt><dd>{{ formatDate(updatedAt) }}</dd>
        </dl>
        <p v-if="status?.history.lastWriteFailure" class="alert warning">本次进程最近一次历史补传失败：{{ writeFailureText[status.history.lastWriteFailure.category] ?? '写入流程失败' }}（{{ formatDate(status.history.lastWriteFailure.at) }}）。这不代表当前仍在失败；可能由网络、权限、数据类型或保留期等原因引起。</p>
        <div class="quick">
          <button class="outline" :disabled="dependencyBusy" @click="testDependency">{{ dependencyBusy ? '探测中…' : '测试历史数据库连接' }}</button>
          <span v-if="dependencyStatus" class="tag" :class="dependencyStatus === '历史数据库可用' ? 'good' : 'warn'">{{ dependencyStatus }}</span>
        </div>
        <p class="sub">测试为只读健康探测：不写入设备、不创建测点，也不会保存配置；历史库未配置时服务端返回 503。</p>
      </section>

      <section class="panel">
        <div class="panel-head"><div><h2>IoTDB 保留期诊断</h2><p class="sub">只报告当前 TTL 与配置保留天数的差异，不会自动修改 IoTDB TTL；修改实际 TTL 仍需 retentionctl 预览并显式确认。</p></div></div>
        <div v-if="ttl" class="status-grid">
          <div class="status-card"><span>TTL 判定</span><strong>{{ ttlText[ttl.status] ?? '未知' }}</strong><small>目标路径 {{ ttl.targetPath ?? 'root.miniscada.**' }}</small></div>
          <div class="status-card"><span>期望保留期（配置值）</span><strong>{{ formatDurationDays(ttl.expectedTTLms) }}</strong><small>来自历史保留天数</small></div>
          <div class="status-card"><span>实际 TTL</span><strong>{{ ttl.targetTTLms === undefined ? '—' : formatDurationDays(ttl.targetTTLms) }}</strong><small>{{ ttl.targetFound === false ? '未找到 TTL 路径' : 'IoTDB 当前值' }}</small></div>
          <div class="status-card"><span>TTL 规则数</span><strong>{{ ttl.ruleCount === undefined ? '—' : formatCount(ttl.ruleCount) }}</strong><small>只读查询</small></div>
        </div>
        <p v-else class="sub">当前未配置可用历史库，无法读取 TTL 诊断。</p>
      </section>
    </div>

    <div class="settings-grid">
      <section class="panel">
        <div class="panel-head"><div><h2>保存 IoTDB 连接（保存后立即生效）</h2><p class="sub">保存后写入配置库；密码以主密钥加密且只写不回显。留空表示保留已保存密码，首次保存必须填写密码。</p></div></div>
        <form class="form-grid" @submit.prevent="saveIoTDB">
          <label>主机<input v-model.trim="iotdbForm.host" required maxlength="255" autocomplete="off"></label>
          <label>端口<input v-model.number="iotdbForm.port" type="number" min="1" max="65535" required></label>
          <label>用户名<input v-model.trim="iotdbForm.username" required maxlength="128" autocomplete="username"></label>
          <label>密码<input v-model="iotdbForm.password" type="password" autocomplete="new-password" maxlength="1024" :placeholder="saved.iotdb?.hasPassword ? '留空表示保留已保存密码' : '首次保存必填'"></label>
          <div class="quick form-actions">
            <button class="primary" :disabled="busy">{{ busy ? '保存中…' : '保存 IoTDB 连接' }}</button>
            <button type="button" class="outline" :disabled="busy" @click="Object.assign(iotdbForm,{host:saved.iotdb?.host??'',port:saved.iotdb?.port??6667,username:saved.iotdb?.username??'',password:''})">取消修改</button>
            <button type="button" class="danger" :disabled="busy || !saved.iotdb" @click="clearIoTDB">清除已保存连接</button>
          </div>
        </form>
        <p class="sub">清除已保存连接需二次确认；清除后重启服务将回落到环境变量配置。主机名不允许空格、斜杠与分号，端口 1–65535，用户名最多 128 字节。</p>
      </section>

      <section class="panel">
        <div class="panel-head"><div><h2>历史保留策略</h2><p class="sub">保留天数用于系统状态中的 TTL 比较基准与报告判定，不会自动修改 IoTDB TTL。</p></div></div>
        <form class="inline-form" @submit.prevent="saveRetention">
          <label>历史保留天数（天）<input v-model.number="historianForm.historyRetentionDays" type="number" min="1" max="36500" required></label>
          <button class="primary" :disabled="busy">{{ busy ? '保存中…' : '保存保留天数' }}</button>
        </form>
        <dl class="kv settings-kv">
          <dt>当前保存值</dt><dd>{{ saved.historyRetentionDays }} 天（设置版本 {{ saved.version }}）</dd>
          <dt>取值范围</dt><dd>1–36500 天，由服务端校验</dd>
          <dt>历史队列</dt><dd>待写入 {{ formatCount(status?.history.queueRows) }} 条 · {{ formatBytes(status?.history.queueBytes) }}；最早待写入 {{ formatDate(status?.history.oldestQueuedAt) }}</dd>
        </dl>
      </section>
    </div>
  </div>
</template>

<style scoped>
.settings-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(380px, 1fr)); gap: 12px; align-items: start; }
.settings-kv { margin-top: 10px; }
.form-actions { margin-top: 0; }
</style>
