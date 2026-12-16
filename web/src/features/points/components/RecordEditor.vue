<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref } from 'vue'
import { ApiError, request } from '../../../shared/api/client'

const props = defineProps<{ kind: 'connections' | 'points'; id: string }>()
const emit = defineEmits<{ close: []; saved: [] }>()
type Detail = { id: string; name: string; version: number; description: string; protocol?: string; hasSecret?: boolean; groupName?: string; code?: string; deviceLabel?: string; unit?: string; precision?: number; enabled?: boolean; scanMs?: number; historyMode?: string; historyMs?: number; deadband?: number; invert?: boolean; options?: unknown; source?: unknown; aliases?: string[] }
const record = ref<Detail | null>(null), json = ref(''), error = ref(''), notice = ref(''), busy = ref(false), needsReload = ref(false)
// B13：保存已写入数据库、但采集器尚未应用时的待“重试应用”状态；applyNotice 保存 details 明细。
const applyPending = ref(false), applyBusy = ref(false), applyNotice = ref('')
const savingPoint = ref(false)
const writesInProgress = computed(() => savingPoint.value || applyBusy.value)
const pointCode = ref<HTMLInputElement|null>(null)
const pointStatus = ref<HTMLElement|null>(null)
const pointApply = ref<HTMLElement|null>(null)
const pointError = ref<HTMLElement|null>(null)
const baseline = ref(''), baselineJSON = ref(''), aliasesJSON = ref(''), baselineAliasesJSON = ref('')
const credentials = reactive({ mode: 'bearer', username: '', password: '', token: '', clientKey: '' })
type PreviewCandidate = { path: string; type: string }
type PreviewSample = { topic: string; qos: number; retained: boolean; payload: string; truncated: boolean; candidates: PreviewCandidate[] }
const preview = reactive({ busy: false, error: '', samples: [] as PreviewSample[], topics: [] as string[], maxMessages: 10, windowMs: 5000 })
const isMQTT = computed(() => props.kind === 'connections' && record.value?.protocol === 'mqtt')
const isHTTP = computed(() => props.kind === 'connections' && record.value?.protocol === 'http')
const isOPCUA = computed(() => props.kind === 'connections' && record.value?.protocol === 'opcua')
const opcMode=computed(()=>String((record.value?.options as {securityMode?:string})?.securityMode||'none').toLowerCase())
const opcLogin=ref('username'),plainConfirmed=ref(false)
const plainLogin=computed(()=>opcLogin.value==='username'&&opcMode.value!=='signandencrypt')
const httpsTarget = computed(() => {
  const value = record.value?.options
  return !!value && typeof value === 'object' && 'url' in value && typeof value.url === 'string' && value.url.startsWith('https://')
})
const dirty = computed(() => !!record.value && (JSON.stringify(record.value) !== baseline.value || json.value !== baselineJSON.value || aliasesJSON.value !== baselineAliasesJSON.value))
function requestClose() {
  if (props.kind==='points') {
    if(writesInProgress.value)return
    if(dirty.value&&!needsReload.value&&!window.confirm('关闭后会丢弃未保存的测点修改，是否继续？')) return
  } else if (busy.value) return
  emit('close')
}
defineExpose({writesInProgress,requestClose})
const tlsBroker = computed(() => {
  const value = record.value?.options
  return !!value && typeof value === 'object' && 'broker' in value && typeof value.broker === 'string' && value.broker.startsWith('ssl://')
})

// 把 ApiError.details（形如 [{field:"collector",reason:"sync_failed"}]）转成可读提示。
function collectorDetailText(details: unknown) {
  if (!Array.isArray(details)) return ''
  const reasonLabels: Record<string, string> = { sync_failed: '同步失败' }
  const parts = details.map(item => {
    if (!item || typeof item !== 'object') return ''
    const { field, reason } = item as { field?: unknown; reason?: unknown }
    if (typeof field !== 'string' || !field) return ''
    if (typeof reason !== 'string' || !reason) return field
    return `${field}：${reasonLabels[reason] ?? reason}`
  }).filter(Boolean)
  return parts.length ? `（${parts.join('；')}）` : ''
}
function isCollectorError(e: unknown): e is ApiError {
  return e instanceof ApiError && e.code === 'COLLECTOR_ERROR'
}
async function load() {
  const next = await request<Detail>(`/${props.kind}/${props.id}`)
  const text = JSON.stringify(props.kind === 'connections' ? next.options : next.source, null, 2)
  record.value = next
  if(next.protocol==='opcua'){
    const auth=(next.options as {authMode?:string})?.authMode
    opcLogin.value=auth==='certificate'?'certificate':auth==='none'&&opcMode.value!=='none'?'none':'username'
    plainConfirmed.value=false
    credentials.clientKey=''
  }
  json.value = text
  baseline.value = JSON.stringify(next)
  baselineJSON.value = text
  aliasesJSON.value = props.kind === 'points' ? JSON.stringify(next.aliases ?? [], null, 2) : ''
  baselineAliasesJSON.value = aliasesJSON.value
  needsReload.value = false
  applyPending.value = false
  applyNotice.value = ''
}
async function reload() {
  busy.value = true; error.value = ''; notice.value = ''
  try { await load(); credentials.username = ''; credentials.password = ''; credentials.token = '' }
  catch (e) { needsReload.value = true; error.value = e instanceof Error ? e.message : '加载失败' }
  finally {
    busy.value = false
    if(props.kind==='points'&&!applyBusy.value){
      await nextTick()
      ;(error.value?pointError.value:pointCode.value)?.focus?.({preventScroll:true})
    }
  }
}
onMounted(reload)

function mqttEndpointChanged(oldOptions: unknown, newOptions: unknown) {
  if (!oldOptions || typeof oldOptions !== 'object' || !newOptions || typeof newOptions !== 'object') return true
  const oldValue = oldOptions as Record<string, unknown>, newValue = newOptions as Record<string, unknown>
  return oldValue.broker !== newValue.broker || (oldValue.caPem ?? '') !== (newValue.caPem ?? '')
}
async function save() {
  const x = record.value
  if (!x || busy.value || needsReload.value) return
  busy.value = true; error.value = ''; notice.value = ''
  let submitted = false
  try {
    const source = JSON.parse(json.value)
    if (isMQTT.value && x.hasSecret && mqttEndpointChanged(x.options, source)) throw Error('修改 MQTT 地址或 CA 前，请先停止连接并清除凭据。')
    if (isHTTP.value && x.hasSecret) {
      const oldValue = (x.options ?? {}) as Record<string, unknown>, newValue = (source ?? {}) as Record<string, unknown>
      if (oldValue.url !== newValue.url || (oldValue.caPem ?? '') !== (newValue.caPem ?? '') || (oldValue.authMode ?? 'none') !== (newValue.authMode ?? 'none')) throw Error('修改 HTTP 地址、CA 或认证方式前，请先停止连接并清除凭据。')
    }
    const aliases = props.kind === 'points' ? JSON.parse(aliasesJSON.value) : undefined
    if (props.kind === 'points' && (!Array.isArray(aliases) || aliases.some(value => typeof value !== 'string'))) throw Error('别名必须是字符串数组。')
    const payload = props.kind === 'connections'
      ? { expectedVersion: x.version, name: x.name, groupName: x.groupName, description: x.description, options: source }
      : { expectedVersion: x.version, code: x.code, name: x.name, deviceLabel: x.deviceLabel, description: x.description, unit: x.unit, precision: x.precision, enabled: x.enabled, scanMs: x.scanMs, historyMode: x.historyMode, historyMs: x.historyMs, deadband: x.deadband, invert: x.invert, source, aliases }
    submitted = true
    if(props.kind==='points'){
      savingPoint.value=true
      void nextTick(()=>pointStatus.value?.focus?.({preventScroll:true}))
    }
    await request(`/${props.kind}/${props.id}`, 'PATCH', payload)
    emit('saved')
  } catch (e) {
    if (isCollectorError(e)) {
      // 配置已写入数据库，只是采集器未应用：置 needsReload 阻止重复保存，提示改为“重试应用”。
      needsReload.value = true
      applyPending.value = true
      applyNotice.value = collectorDetailText(e.details)
      error.value = ''
    } else {
      const reason = e instanceof Error ? e.message : '保存失败'
      const definitelyRejectedPoint = props.kind==='points' && e instanceof ApiError &&
        e.status>=400 && e.status<500 && e.status!==408 && e.status!==409
      if (submitted && !definitelyRejectedPoint) {
        needsReload.value = true
        error.value = props.kind==='points' && e instanceof ApiError && e.status===409
          ? `${reason}。请重新加载最新版本后比较，避免覆盖其他修改。`
          : `${reason}。操作结果可能已改变，请重新加载后检查。`
      }
      else error.value = reason
    }
  }
  finally {
    busy.value = false; savingPoint.value = false
    if(props.kind==='points'&&(error.value||applyPending.value)){
      await nextTick()
      ;(pointError.value??pointApply.value??pointStatus.value)?.focus?.({preventScroll:true})
    }
  }
}

// B13：只重新应用数据库里已保存的配置，不重发 PATCH（避免重复写配置或版本冲突）。
async function retryApply() {
  if (!applyPending.value || applyBusy.value || busy.value) return
  applyBusy.value = true; error.value = ''; applyNotice.value = ''
  if(props.kind==='points')void nextTick(()=>pointStatus.value?.focus?.({preventScroll:true}))
  try {
    await request('/system/collector/resync', 'POST')
    applyPending.value = false
    await reload()
    if (!error.value) notice.value = '采集器已重新应用。'
  } catch (e) {
    // 失败时保持 applyPending，按钮可再次点击；只由用户手动触发，不做自动重试。
    const reason = e instanceof Error ? e.message : '重试应用失败'
    applyNotice.value = e instanceof ApiError ? collectorDetailText(e.details) : ''
    error.value = `采集器重新应用失败：${reason}`
  } finally {
    applyBusy.value = false
    if(props.kind==='points'){
      await nextTick()
      ;(pointError.value??pointStatus.value??pointCode.value)?.focus?.({preventScroll:true})
    }
  }
}

async function previewMessages() {
  const x = record.value
  if (!x || !isMQTT.value || preview.busy || needsReload.value || dirty.value) return
  preview.busy = true; preview.error = ''; preview.samples = []; preview.topics = []
  try {
    const result = await request<{ topics: string[]; samples: PreviewSample[] }>(`/connections/${props.id}/mqtt-preview`, 'POST', { maxMessages: preview.maxMessages, windowMs: preview.windowMs })
    preview.topics = Array.isArray(result?.topics) ? result.topics : []
    preview.samples = Array.isArray(result?.samples) ? result.samples : []
  } catch (e) {
    preview.error = e instanceof Error ? e.message : '消息预览失败'
  } finally {
    preview.busy = false
  }
}

async function setCredentials(action: 'replace' | 'clear') {
  const x = record.value
  if (!x || (!isMQTT.value && !isHTTP.value && !isOPCUA.value) || x.enabled || busy.value || needsReload.value || dirty.value) return
  const bytes = new TextEncoder()
  const valid = (v: string) => !!v && !v.includes('\0') && bytes.encode(v).length <= 1024
  if (action === 'replace') {
    if (isMQTT.value) {
      if (!tlsBroker.value) { error.value = '设置凭据需要 ssl:// TLS 连接。'; return }
      if (!valid(credentials.username) || !valid(credentials.password)) { error.value = '用户名和密码均不能为空，且各不超过 1024 字节。'; return }
    } else if (isOPCUA.value) {
      if(plainLogin.value&&!plainConfirmed.value){error.value='请确认非加密登录';return}
      if(opcLogin.value==='username'&&(!valid(credentials.username)||!valid(credentials.password))){error.value='请填写用户名和密码';return}
      if(opcMode.value!=='none'&&!credentials.clientKey){error.value='请填写客户端私钥';return}
    } else {
      if (!httpsTarget.value) { error.value = '设置凭据需要 https:// 连接。'; return }
      if (credentials.mode === 'bearer' ? !valid(credentials.token) : (!valid(credentials.username) || !valid(credentials.password))) { error.value = credentials.mode === 'bearer' ? '令牌不能为空且不超过 1024 字节。' : '用户名和密码均不能为空，且各不超过 1024 字节。'; return }
    }
  } else if (!x.hasSecret || !confirm('确定清除该连接保存的凭据？')) return
  busy.value = true; error.value = ''; notice.value = ''
  let changed = false
  try {
    const payload = action === 'replace'
      ? isOPCUA.value
        ? { expectedVersion: x.version, action, mode:opcLogin.value,allowUnencryptedPassword:plainLogin.value&&plainConfirmed.value,
          ...(opcLogin.value==='username'?{username:credentials.username,password:credentials.password}:{}),clientKey:opcMode.value==='none'?'':credentials.clientKey }
        : isHTTP.value
          ? { expectedVersion: x.version, action, mode: credentials.mode, token: credentials.token, username: credentials.username, password: credentials.password }
          : { expectedVersion: x.version, action, username: credentials.username, password: credentials.password }
      : { expectedVersion: x.version, action }
    await request(`/connections/${props.id}/credentials`, 'PUT', payload)
    changed = true
    credentials.username = ''; credentials.password = ''; credentials.token = ''; credentials.clientKey = ''; plainConfirmed.value=false
    needsReload.value = true
    await load()
    notice.value = action === 'replace' ? '凭据已更新。' : '凭据已清除。'
  } catch (e) {
    needsReload.value = true
    const reason = e instanceof Error ? e.message : '操作失败'
    error.value = changed ? `凭据操作已保存，但刷新详情失败：${reason}。请重新加载。` : `${reason}。操作结果可能未更新，请重新加载后检查。`
  } finally {
    credentials.password = ''
    credentials.token = ''
    credentials.clientKey = ''
    busy.value = false
  }
}
</script>

<template>
  <section class="panel">
    <div class="panel-head"><h2>编辑{{ kind === 'connections' ? '连接' : '测点' }}</h2><button type="button" class="text-button" :disabled="busy || (kind==='points' && writesInProgress)" @click="requestClose">关闭</button></div>
    <div v-if="error" ref="pointError" class="alert error" role="alert" :tabindex="kind==='points'?-1:undefined">{{ error }}</div>
    <p v-if="kind==='points' && (writesInProgress||(!record && busy)||notice)" ref="pointStatus" class="sub" role="status" tabindex="-1">{{ savingPoint?'正在保存测点…':applyBusy?'正在重新应用采集配置…':notice||'正在读取测点…' }}</p>
    <div v-else-if="notice" class="visually-hidden">{{ notice }}</div>
    <div v-if="applyPending" class="alert warning" role="alert" ref="pointApply" :tabindex="kind==='points'?-1:undefined">配置已保存，但采集器尚未应用{{ applyNotice }}。请点击“重试应用”重新应用，或重新加载后检查。<button type="button" class="outline" :disabled="applyBusy || busy" @click="retryApply">{{ applyBusy ? '正在重试应用…' : '重试应用' }}</button></div>
    <form v-if="record" class="point-form" @submit.prevent="save">
      <fieldset v-if="kind==='points'" class="record-point-grid" :disabled="busy || applyBusy">
      <label>代码<input ref="pointCode" v-model="record.code" required maxlength="120"></label>
        <label>名称<input v-model="record.name" required maxlength="120"></label>
        <label>设备标签<input v-model="record.deviceLabel"></label><label>单位<input v-model="record.unit"></label>
        <label>精度<input v-model.number="record.precision" type="number" min="0" max="12"></label><label>采样周期（毫秒）<input v-model.number="record.scanMs" type="number" min="100" max="3600000"></label>
        <label>历史策略<select v-model="record.historyMode"><option value="off">关闭</option><option value="interval">定期</option><option value="change">变化</option><option value="all">全部</option></select></label>
        <label>历史间隔（毫秒）<input v-model.number="record.historyMs" type="number" min="100" max="86400000"></label><label>死区<input v-model.number="record.deadband" type="number" min="0" step="any"></label>
        <label><input v-model="record.enabled" type="checkbox" class="record-enabled"> 启用</label>
        <label class="record-span">备注<input v-model="record.description"></label>
        <details class="record-span" open>
          <summary>协议地址与测点别名</summary>
          <label>测点别名（JSON 字符串数组，最多 100 个）<textarea v-model="aliasesJSON" spellcheck="false"></textarea><span class="sub">保留原始空格和大小写；不同测点可使用相同别名。</span></label>
          <label>协议地址（JSON）<textarea v-model="json" spellcheck="false"></textarea></label>
        </details>
      </fieldset>
      <template v-else>
        <label>名称<input v-model="record.name" required maxlength="120"></label>
        <label>分组<input v-model="record.groupName"></label>
        <label>备注<input v-model="record.description"></label>
        <label style="flex-basis:100%">协议配置（JSON）<textarea v-model="json" spellcheck="false" style="width:100%;height:110px;margin-top:8px;border:1px solid var(--c-line);padding:10px;font:13px monospace"></textarea></label>
      </template>
      <button class="primary" :disabled="busy || needsReload || (kind==='points' && applyBusy)">{{ savingPoint?'正在保存…':'保存修改' }}</button>
    </form>
    <p class="sub">协议、测点类型与所属连接不能直接更改。保存时会检查版本，避免覆盖其他修改。</p>
    <template v-if="record && isMQTT">
      <h3>MQTT 凭据</h3>
      <p class="sub">{{ record.hasSecret ? '已保存凭据（不会回填用户名或密码）。' : '尚未保存凭据。' }} 修改 MQTT 地址或 CA 前，请先停止连接并清除凭据。</p>
      <p v-if="record.enabled" class="alert warning">请先停止连接，再管理凭据。</p>
      <template v-else>
        <p v-if="!tlsBroker" class="alert warning">设置凭据需要使用 ssl:// TLS 连接；已保存的凭据仍可清除。</p>
        <p v-if="dirty" class="alert warning">请先保存或重新加载未保存的修改，再管理凭据。</p>
        <form class="point-form" @submit.prevent="setCredentials('replace')" autocomplete="off">
          <label>MQTT 用户名<input v-model="credentials.username" autocomplete="off" maxlength="1024" required :disabled="busy || needsReload || dirty || !tlsBroker"></label>
          <label>MQTT 密码<input v-model="credentials.password" type="password" autocomplete="new-password" maxlength="1024" required :disabled="busy || needsReload || dirty || !tlsBroker"></label>
          <button class="primary" :disabled="busy || needsReload || dirty || !tlsBroker">{{ record.hasSecret ? '替换凭据' : '保存凭据' }}</button>
          <button type="button" class="outline" :disabled="busy || needsReload || dirty || !record.hasSecret" @click="setCredentials('clear')">清除凭据</button>
        </form>
      </template>
    </template>
    <template v-if="record && isMQTT">
      <h3>消息候选预览</h3>
      <p class="sub">短暂订阅该连接的 topic，读取真实报文并列出 JSON 字段路径与类型，仅用于配置测点；不会创建测点或写入设备。</p>
      <p v-if="record.enabled" class="alert warning">预览会与采集同时订阅同一 topic；如需避免重复负载，可先停止连接。</p>
      <p v-if="dirty" class="alert warning">请先保存或重新加载未保存的修改，再预览消息。</p>
      <p v-if="preview.error" class="alert error" role="alert">{{ preview.error }}</p>
      <form class="point-form" @submit.prevent="previewMessages">
        <label>最多消息数<input v-model.number="preview.maxMessages" type="number" min="1" max="50" required :disabled="preview.busy || needsReload || dirty"></label>
        <label>订阅时长（毫秒）<input v-model.number="preview.windowMs" type="number" min="500" max="15000" required :disabled="preview.busy || needsReload || dirty"></label>
        <button class="primary" :disabled="preview.busy || needsReload || dirty">{{ preview.busy ? '订阅中…' : '开始预览' }}</button>
      </form>
      <template v-if="preview.samples.length">
        <p class="sub">订阅主题：{{ preview.topics.join('、') }}</p>
        <div class="table-wrap"><table><thead><tr><th>主题</th><th>QoS</th><th>保留</th><th>报文（截断）</th><th>候选字段</th></tr></thead><tbody><tr v-for="sample in preview.samples" :key="sample.topic"><td>{{ sample.topic }}</td><td>{{ sample.qos }}</td><td>{{ sample.retained ? '是' : '否' }}</td><td><code>{{ sample.payload }}</code><template v-if="sample.truncated">…</template></td><td><template v-if="sample.candidates.length"><span v-for="candidate in sample.candidates" :key="candidate.path" class="tag">{{ candidate.path }}（{{ candidate.type }}）</span></template><template v-else>非 JSON 或无标量字段</template></td></tr></tbody></table></div>
      </template>
      <p v-else-if="!preview.busy && !preview.error" class="sub">尚未预览；若连接没有测点，请先在下方协议配置或测点页配置 topic。</p>
    </template>
    <template v-if="record && isHTTP">
      <h3>HTTP 凭据</h3>
      <p class="sub">{{ record.hasSecret ? '已保存凭据（不会回填令牌或密码）。' : '尚未保存凭据。' }} 修改 URL、CA 或认证方式前，请先停止连接并清除凭据。</p>
      <p v-if="record.enabled" class="alert warning">请先停止连接，再管理凭据。</p>
      <template v-else>
        <p v-if="!httpsTarget" class="alert warning">设置凭据需要 https:// 连接；已保存的凭据仍可清除。</p>
        <p v-if="dirty" class="alert warning">请先保存或重新加载未保存的修改，再管理凭据。</p>
        <form class="point-form" @submit.prevent="setCredentials('replace')" autocomplete="off">
          <label>认证方式<select v-model="credentials.mode" :disabled="busy || needsReload || dirty || !httpsTarget"><option value="bearer">Bearer 令牌</option><option value="basic">Basic 用户名密码</option></select></label>
          <label v-if="credentials.mode === 'bearer'">令牌<input v-model="credentials.token" type="password" autocomplete="new-password" maxlength="1024" required :disabled="busy || needsReload || dirty || !httpsTarget"></label>
          <template v-else>
            <label>HTTP 用户名<input v-model="credentials.username" autocomplete="off" maxlength="1024" required :disabled="busy || needsReload || dirty || !httpsTarget"></label>
            <label>HTTP 密码<input v-model="credentials.password" type="password" autocomplete="new-password" maxlength="1024" required :disabled="busy || needsReload || dirty || !httpsTarget"></label>
          </template>
          <button class="primary" :disabled="busy || needsReload || dirty || !httpsTarget">{{ record.hasSecret ? '替换凭据' : '保存凭据' }}</button>
          <button type="button" class="outline" :disabled="busy || needsReload || dirty || !record.hasSecret" @click="setCredentials('clear')">清除凭据</button>
        </form>
      </template>
    </template>
    <template v-if="record && isOPCUA">
      <h3>OPC UA 登录凭据</h3>
      <p v-if="record.enabled" class="alert warning">请先停止连接，再管理凭据。</p>
      <p v-if="dirty" class="alert warning">请先保存或重新加载未保存的修改，再管理凭据。</p>
      <template v-if="!record.enabled">
        <form class="point-form" @submit.prevent="setCredentials('replace')" autocomplete="off">
          <label>登录方式<select v-model="opcLogin" @change="plainConfirmed=false"><option value="username">用户名密码</option><option v-if="opcMode!=='none'" value="certificate">X.509 证书</option><option v-if="opcMode!=='none'" value="none">匿名</option></select></label>
          <template v-if="opcLogin==='username'">
           <label>OPC UA 用户名<input v-model="credentials.username" autocomplete="off" maxlength="1024" required></label>
           <label>OPC UA 密码<input v-model="credentials.password" type="password" autocomplete="new-password" maxlength="1024" required></label>
           <label v-if="plainLogin" style="flex-basis:100%"><span><input type="checkbox" required v-model="plainConfirmed"> 允许非加密登录，密码可能以明文发送，仅限可信隔离网络</span></label>
          </template>
          <label v-if="opcMode!=='none'" style="flex-basis:100%">客户端私钥 PEM<textarea v-model="credentials.clientKey" maxlength="16384" rows="4" required style="-webkit-text-security:disc"></textarea></label>
          <button class="primary" :disabled="busy || needsReload || dirty">{{ record.hasSecret ? '替换凭据' : '保存凭据' }}</button>
          <button type="button" class="outline" :disabled="busy || needsReload || dirty || !record.hasSecret" @click="setCredentials('clear')">清除凭据</button>
        </form>
      </template>
    </template>
    <button v-if="(needsReload || (record && dirty)) && (kind !== 'points' || !applyPending)" type="button" class="outline" :disabled="busy || (kind==='points' && applyBusy)" @click="reload">{{ record ? '重新加载并放弃未保存的修改' : '重试读取' }}</button>
  </section>
</template>

<style scoped>
.record-point-grid { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:12px; border:0; min-inline-size:0; padding:0; margin:0; flex:1 0 100%; }
.record-point-grid label { display:grid; gap:5px; min-inline-size:0; }
.record-point-grid label:has(.record-enabled) { display:flex; align-items:center; }
.record-point-grid .record-enabled { inline-size:auto; min-block-size:0; }
.record-point-grid .record-span { grid-column:1/-1; min-inline-size:0; }
.record-point-grid textarea { width:100%; height:90px; margin-block-end:6px; font-family:var(--font-mono,monospace); }
@media(max-width:560px) { .record-point-grid { grid-template-columns:minmax(0,1fr); } }
</style>
