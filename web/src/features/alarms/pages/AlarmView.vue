<script setup lang="ts">
import { formatInZone } from '../../../shared/time/time'
import { configuredTimeZone } from '../../../shared/time/timeZone'
import { computed, nextTick, onMounted, onUnmounted, ref } from 'vue'
import AppModal from '../../../components/ui/AppModal.vue'
import AlarmPointContext from './AlarmPointContext.vue'
import ActiveAlarmsOverview from './ActiveAlarmsOverview.vue'
import type {ActiveAlarmRow} from './activeAlarmOverview'
import {alarmSeverityLabel,type AlarmSeverity} from '../../../shared/presentation/alarmSeverity'
import { ApiError, request, type Page, type Point } from '../../../shared/api/client'

type Comparator = 'high' | 'low' | 'boolean' | 'stale' | 'mqtt_link' | 'modbus_tcp_link' | 'opcua_link'
type Kind = 'activated' | 'recovered' | 'acknowledged'
type Rule = { id: string; enabled: boolean; configurationVersion: string; pointId: string; pointArchived: boolean; severity: AlarmSeverity; comparator: Comparator; threshold?: number; target?: boolean; deadband?: number; durationMs: number; maxGapMs: number }
type AlarmEvent = { sequence: string; kind: Kind; occurredAt: string; activationSequence?: string; actor?: string }
type AckTarget = Readonly<{
  ruleId: string; pointId: string; scope: number; sequence: string; occurredAt: string
  pointName?: string; pointCode?: string; comparator: Comparator; threshold?: number; target?: boolean
}>

const labels: Record<Comparator, string> = { high: '高限', low: '低限', boolean: '布尔', stale: '点位过期', mqtt_link: 'MQTT 通信中断', modbus_tcp_link: 'Modbus TCP 通信中断', opcua_link: 'OPC UA 会话中断' }
const states: Record<Kind, string> = { activated: '触发', recovered: '恢复', acknowledged: '已确认' }
const selected = ref<Rule>()
const activePoint = ref<Pick<ActiveAlarmRow, 'pointId' | 'pointCode' | 'pointName'>>()
const rules = ref<Rule[]>([])
const events = ref<AlarmEvent[]>([])
const points = ref<Point[]>([])
const nextRule = ref('')
const nextEvent = ref('')
const search = ref('')
const pointId = ref('')
const comparator = ref<Comparator>('high')
const severity=ref<AlarmSeverity>('warning')
const threshold = ref<number | string>('')
const deadband = ref<number | string>(0)
const duration = ref<number | string>(0)
const maxGap = ref<number | string>(0)
const target = ref(true)
const editing = ref(false)
const writing = ref(false)
const loadingRules = ref(false)
const loadingEvents = ref(false)
const loadingPoints = ref(false)
const error = ref('')
const status = ref('')
const acking = ref('')
const ackTarget = ref<AckTarget | null>(null)
const ackError = ref('')
const eventScope = ref(0)
let mounted = true
let ruleRequest: AbortController | undefined
let eventRequest: AbortController | undefined
let pointRequest: AbortController | undefined
let ruleNavigation: AbortController | undefined

const eventKind = ref<Kind | ''>('')
const activationID = ref('')
const activationTime = ref('')
const activePanel = ref<HTMLElement>()
const activeOverview = ref<InstanceType<typeof ActiveAlarmsOverview>>()
const eventPanel = ref<HTMLElement>()
const eventHeading = ref<HTMLElement>()
const recovered = computed(() => new Set(events.value.filter(e => e.kind === 'recovered').map(e => e.activationSequence)))
const activation = computed(() => events.value.find(e => e.kind === 'activated' && (activationID.value ? e.sequence===activationID.value : e.occurredAt === activationTime.value))?.sequence)
const shownEvents = computed(() => events.value.filter(e =>
  (!eventKind.value || e.kind === eventKind.value) &&
  (!activationTime.value || (activation.value && (e.sequence === activation.value || e.activationSequence === activation.value)))))
const acknowledged = computed(() => new Set(events.value.filter(e => e.kind === 'acknowledged').map(e => e.activationSequence)))
const pointDetails = computed(() => new Map(points.value.map(p => [p.id, p])))
const selectedPoint = computed(() => selected.value && pointDetails.value.get(selected.value.pointId))
const path = (id: string) => '/alarms/rules/' + encodeURIComponent(id)
const errorMessage = (err: unknown) => err instanceof Error ? err.message : '请求失败'
const health = (c: Comparator) => c === 'stale' || c === 'mqtt_link' || c === 'modbus_tcp_link' || c === 'opcua_link'
const allowed = (point: Point) => !point.archived && (health(comparator.value) || (comparator.value === 'boolean' ? point.type === 'bool' : ['int32', 'float32', 'float64'].includes(point.type)))
const rowText = (r: Rule) => health(r.comparator) ? labels[r.comparator] : labels[r.comparator] + ' ' + (r.comparator === 'boolean' ? (r.target ? '真' : '假') : String(r.threshold))
const bySequence = (a: AlarmEvent, b: AlarmEvent) => a.sequence.length - b.sequence.length || a.sequence.localeCompare(b.sequence)
const eventDate = (iso: string) => formatInZone(iso, configuredTimeZone.value)

const ruleRead = ref<{ message: string; append: boolean } | null>(null)
const eventRead = ref<{ message: string; append: boolean } | null>(null)
const sameAckScope = (target: AckTarget) => {
  const rule = selected.value
  return !!rule && eventScope.value === target.scope && rule.id === target.ruleId && rule.pointId === target.pointId
}
const ackCurrent = computed(() => {
  const target = ackTarget.value
  return !!target && sameAckScope(target) && !loadingEvents.value && !eventRead.value &&
    !acknowledged.value.has(target.sequence) && shownEvents.value.some(item =>
      item.kind === 'activated' && item.sequence === target.sequence && item.occurredAt === target.occurredAt)
})
const ackRecovery = computed(() => {
  const target = ackTarget.value
  return target && sameAckScope(target)
    ? events.value.find(item => item.kind === 'recovered' && item.activationSequence === target.sequence)
    : undefined
})

async function loadRules(append = false) {
  ruleRequest?.abort()
  const c = ruleRequest = new AbortController()
  const cursor = append ? '&afterId=' + encodeURIComponent(nextRule.value) : ''
  loadingRules.value = true
  ruleRead.value = null
  try {
    const r = await request<{ rules: Rule[]; nextAfterId: string }>('/alarms/rules?limit=50' + cursor, 'GET', undefined, c.signal)
    if (c.signal.aborted) return
    rules.value = append ? [...rules.value, ...r.rules] : r.rules
    nextRule.value = r.nextAfterId
  } catch (e) { if (!c.signal.aborted && ruleRequest === c) ruleRead.value = { message: errorMessage(e), append } }
  finally { if (ruleRequest === c) loadingRules.value = false }
}

async function loadPoints() {
  pointRequest?.abort()
  const c = pointRequest = new AbortController()
  loadingPoints.value = true
  try {
    const found = await request<Page<Point>>('/points?pageSize=50&q=' + encodeURIComponent(search.value.trim()), 'GET', undefined, c.signal)
    if (!c.signal.aborted) points.value = found.items
  } catch (e) { if (!c.signal.aborted) error.value = errorMessage(e) }
  finally { if (pointRequest === c) loadingPoints.value = false }
}

async function loadEvents(ruleId: string, append = false) {
  eventRequest?.abort()
  const c = eventRequest = new AbortController()
  const anchor = activationTime.value && activationID.value ? BigInt(activationID.value)-1n : 0n
  const after = append ? nextEvent.value : anchor>0n ? String(anchor) : ''
  const cursor = after ? '&afterSequence='+encodeURIComponent(after) : ''
  loadingEvents.value = true
  eventRead.value = null
  try {
    const r = await request<{ items: AlarmEvent[]; nextAfterSequence?: string }>(path(ruleId) + '/events?limit=50' + cursor, 'GET', undefined, c.signal)
    if (c.signal.aborted || selected.value?.id !== ruleId) return
    const all = new Map((append ? events.value : []).map(item => [item.sequence, item]))
    for (const item of r.items) all.set(item.sequence, item)
    events.value = [...all.values()].sort(bySequence)
    nextEvent.value = r.nextAfterSequence || ''
  } catch (e) { if (!c.signal.aborted && eventRequest === c && selected.value?.id === ruleId) eventRead.value = { message: errorMessage(e), append } }
  finally { if (eventRequest === c) loadingEvents.value = false }
}

function select(rule: Rule, active?:ActiveAlarmRow) {
  ruleNavigation?.abort()
  eventScope.value++
  selected.value = rule
  activePoint.value = active?.pointId === rule.pointId ? active : undefined
  activationTime.value = active?.activatedAt ?? ''
  activationID.value = active?.activationSequence ?? ''
  eventKind.value = ''
  events.value = []
  nextEvent.value = ''
  error.value = ''
  status.value = ''
  void loadEvents(rule.id)
}

async function inspectActive(row:ActiveAlarmRow){
  ruleNavigation?.abort()
  const c=ruleNavigation=new AbortController()
  error.value='';status.value=''
  try{
    const page=await request<{rules:Rule[]}>('/alarms/rules?limit=100&pointId='+encodeURIComponent(row.pointId),'GET',undefined,c.signal)
    if(!mounted||c.signal.aborted)return
    const rule=page.rules.find(r=>r.id===row.ruleId)
    if(!rule){error.value='报警规则已变化，请刷新当前报警';return}
    select(rule,row)
    eventPanel.value?.scrollIntoView({block:'center'})
  }catch(e){if(mounted&&!c.signal.aborted)error.value=errorMessage(e)}
}

async function create() {
  if (writing.value) return
  error.value = ''
  status.value = ''
  const point = points.value.find(item => item.id === pointId.value)
  const positiveGap = typeof maxGap.value === 'number' && Number.isInteger(maxGap.value) && maxGap.value >= 0
  const durationValid = typeof duration.value === 'number' && Number.isInteger(duration.value) && duration.value >= 0
  const isHealth = health(comparator.value)
  const numeric = comparator.value === 'high' || comparator.value === 'low'
  if (!point || !allowed(point) || (!isHealth && (!durationValid || !positiveGap || (Number(duration.value) > 0 && Number(maxGap.value) === 0))) ||
      (numeric && (typeof threshold.value !== 'number' || !Number.isFinite(threshold.value) || typeof deadband.value !== 'number' || !Number.isFinite(deadband.value) || deadband.value < 0))) {
    error.value = '请选择类型匹配的点位，并填写有效的阈值及延时参数。'
    return
  }
  writing.value = true
  try {
    const r = await request<Rule>('/alarms/rules', 'POST', {
      pointId: point.id, comparator: comparator.value, severity:severity.value, durationMs: isHealth ? 0 : duration.value, maxGapMs: isHealth ? 0 : maxGap.value,
      ...(comparator.value === 'boolean' ? { target: target.value } : numeric ? { threshold: threshold.value, deadband: deadband.value } : {}),
    })
    if (!mounted) return
    editing.value = false
    select(r)
    status.value = '规则已保存'
    void loadRules()
  } catch (e) { if (mounted) error.value = errorMessage(e) }
  finally { writing.value = false }
}

async function changeRuleEnabled() {
  const r = selected.value
  if (!r || writing.value || !r.configurationVersion || (r.pointArchived && !r.enabled)) return
  writing.value = true
  error.value = ''
  status.value = ''
  try {
    const next = await request<Pick<Rule, 'enabled' | 'configurationVersion'>>(path(r.id) + '/enabled', 'PUT', {
      enabled: !r.enabled, expectedVersion: r.configurationVersion,
    })
    if (!mounted) return
    const current = {...r, ...next}
    rules.value = rules.value.map(rule => rule.id === r.id ? current : rule)
    if (selected.value?.id === r.id) {
      selected.value = current
      status.value = next.enabled ? '规则已重新启用，等待新的观测' : '规则已停用，历史事件保留'
    }
  } catch(e) {
    if (!mounted || selected.value?.id !== r.id) return
    error.value = errorMessage(e)
    if (e instanceof ApiError && e.code === 'CONFLICT') {
      // Fetch this point's definitions rather than dropping the selected rule
      // from a later global page. Never automatically replay the write.
      try {
        const result = await request<{rules: Rule[]}>('/alarms/rules?limit=100&pointId='+encodeURIComponent(r.pointId))
        const current = result.rules.find(rule => rule.id === r.id)
        if (mounted && current) {
          rules.value = rules.value.map(rule => rule.id === r.id ? current : rule)
          if (selected.value?.id === r.id) selected.value = current
        }
      } catch { /* leave the original error visible; reloading is safe */ }
    }
  } finally { writing.value = false }
}

function askAck(item: AlarmEvent) {
  const rule = selected.value
  if (!rule || item.kind !== 'activated' || loadingEvents.value || eventRead.value ||
      acking.value || ackTarget.value || acknowledged.value.has(item.sequence)) return
  const point = selectedPoint.value
  ackError.value = ''
  ackTarget.value = {
    ruleId: rule.id, pointId: rule.pointId, scope: eventScope.value,
    sequence: item.sequence, occurredAt: item.occurredAt,
    pointName: point?.name || activePoint.value?.pointName,
    pointCode: point?.code || activePoint.value?.pointCode, comparator: rule.comparator,
    threshold: rule.threshold, target: rule.target,
  }
}

function dismissAck() {
  if (acking.value) return
  ackTarget.value = null
  ackError.value = ''
}

async function confirmAck() {
  const target = ackTarget.value
  if (!target || acking.value || !ackCurrent.value) return
  acking.value = target.sequence
  ackError.value = ''
  status.value = ''
  let succeeded = false
  try {
    const result = await request<{ event: AlarmEvent; created: boolean }>(
      path(target.ruleId) + '/activations/' + encodeURIComponent(target.sequence) + '/ack', 'POST',
    )
    if (!mounted) return
    succeeded = true
    activeOverview.value?.refreshIfOpen()
    if (sameAckScope(target)) {
      if (!events.value.some(e => e.sequence === result.event.sequence)) events.value = [...events.value, result.event].sort(bySequence)
      status.value = '报警已确认，不改变报警条件'
    } else {
      status.value = '原触发 #' + target.sequence + ' 已确认，不改变报警条件'
    }
  } catch (e) {
    if (mounted) ackError.value = errorMessage(e)
  } finally {
    acking.value = ''
    if (mounted && succeeded) {
      dismissAck()
      await nextTick()
      if (sameAckScope(target)) eventHeading.value?.focus({ preventScroll: true })
    }
  }
}

onMounted(() => { void loadRules(); void loadPoints() })
onUnmounted(() => { mounted = false; ruleNavigation?.abort(); ruleRequest?.abort(); eventRequest?.abort(); pointRequest?.abort() })
</script>

<template>
  <section class="alarm-page" aria-label="报警管理">
    <header><h2>报警管理</h2><button class="primary" type="button" :disabled="writing" @click="editing = !editing">{{ editing ? '收起' : '新建规则' }}</button></header>
    <p v-if="error" role="alert">{{ error }}</p>
    <p v-if="status" role="status">{{ status }}</p>
    <div ref="activePanel"><ActiveAlarmsOverview ref="activeOverview" @inspect="inspectActive"/></div>
    <section v-if="editing" class="panel" aria-label="新建规则">
      <form class="controls" @submit.prevent="loadPoints()">
        <label>搜索点位 <input v-model="search" maxlength="60" /></label>
        <button class="outline" type="submit" :disabled="loadingPoints">搜索</button>
      </form>
      <form class="controls" @submit.prevent="create">
        <label>规则类型 <select v-model="comparator" @change="pointId = ''; threshold = ''; target = true; duration = deadband = maxGap = 0; error = ''"><option value="high">高限</option><option value="low">低限</option><option value="boolean">布尔</option><option value="stale">点位过期</option><option value="mqtt_link">MQTT 通信中断</option><option value="modbus_tcp_link">Modbus TCP 通信中断</option><option value="opcua_link">OPC UA 会话中断</option></select></label>
        <label>报警等级 <select v-model="severity"><option value="info">提示</option><option value="warning">预警</option><option value="critical">严重</option></select></label>
        <label>点位 <select v-model="pointId" required><option value="">请选择</option><option v-for="p in points.filter(allowed)" :key="p.id" :value="p.id">{{ p.code }} · {{ p.name }}</option></select></label>
        <label v-if="comparator === 'boolean'">目标值 <select v-model="target"><option :value="true">真</option><option :value="false">假</option></select></label>
        <template v-else-if="!health(comparator)">
          <label>阈值 <input v-model.number="threshold" type="number" step="any" required /></label>
          <label>回差 <input v-model.number="deadband" type="number" min="0" step="any" required /></label>
        </template>
        <p v-if="comparator === 'stale'" class="sub">沿用采集器的点位过期设置；新鲜正常样本才能恢复。</p>
        <p v-else-if="comparator === 'mqtt_link'" class="sub">仅 MQTT 点位；Broker 重新接受订阅后恢复。</p>
        <p v-else-if="comparator === 'modbus_tcp_link'" class="sub">仅 Modbus TCP 点位。报警监测配置的 TCP 端点，不代表网关下游每台设备。</p>
        <p v-else-if="comparator === 'opcua_link'" class="sub">仅 OPC UA 点位；监测 UA 会话，不把单点坏质量或无权限当作断线。</p>
        <template v-else>
        <label>持续时间（ms） <input v-model.number="duration" type="number" min="0" max="86400000" required /></label>
        <label>最大采样间隔（ms） <input v-model.number="maxGap" type="number" min="0" max="86400000" required /></label>
        </template>
        <button class="primary" type="submit" :disabled="writing">保存规则</button>
      </form>
    </section>
    <div class="panel alarm-workbench">
      <div class="alarm-grid">
        <section class="rule-box" aria-label="报警规则" :aria-busy="loadingRules">
          <header class="rule-head"><h3>规则</h3><span v-if="rules.length" class="sub scope-count">已加载 {{ rules.length }} 条规则<template v-if="nextRule">，仍可加载更多</template></span></header>
          <div v-if="ruleRead" class="alert error workbench-read-error" role="alert">
            <span>{{ ruleRead.message }}</span><button type="button" class="text-button" @click="loadRules(ruleRead.append)">重试规则</button>
          </div>
          <p v-if="!rules.length && !ruleRead" class="rule-empty sub" role="status">{{ loadingRules ? '正在读取规则…' : '暂无规则' }}</p>
          <ul v-if="rules.length" class="rule-list">
            <li v-for="rule in rules" :key="rule.id">
              <button :aria-pressed="selected?.id === rule.id" class="rule-option" type="button" @click="select(rule)">
                <strong class="rule-title">{{ pointDetails.get(rule.pointId)?.code || rule.pointId.slice(0, 8) }}</strong>
                <span v-if="pointDetails.get(rule.pointId)?.name" class="rule-name">{{ pointDetails.get(rule.pointId)?.name }}</span>
                <span class="rule-meta">
                  <span>{{ rowText(rule) }}</span><span class="workbench-status severity-tag" :data-severity="rule.severity" :data-tone="rule.severity==='critical'?'invalid':rule.severity==='warning'?'warning':'info'">{{alarmSeverityLabel(rule.severity)}}</span><span v-if="rule.pointArchived">已归档</span><span v-else-if="!rule.enabled">已停用</span>
                </span>
              </button>
            </li>
          </ul>
          <button v-if="nextRule" class="outline load-more" type="button" :disabled="loadingRules" @click="loadRules(true)">更多规则</button>
        </section>
        <section class="events-box" aria-label="报警事件" :aria-busy="loadingEvents">
          <header ref="eventPanel"><h3 ref="eventHeading" tabindex="-1">事件 <span v-if="selected" class="workbench-status severity-tag" :data-severity="selected.severity" :data-tone="selected.severity==='critical'?'invalid':selected.severity==='warning'?'warning':'info'">{{alarmSeverityLabel(selected.severity)}}</span></h3><button v-if="selected" class="outline" type="button" :disabled="loadingEvents || !!acking" @click="loadEvents(selected.id)">刷新</button></header>
          <p v-if="selected" class="event-selection sub">
            <strong>{{ selectedPoint?.code || selected.pointId.slice(0,8) }}</strong><template v-if="selectedPoint?.name"> · {{ selectedPoint.name }}</template> · {{ rowText(selected) }}
          </p>
          <div v-if="selected?.configurationVersion" class="rule-configuration">
            <span>{{ selected.enabled ? '规则已启用' : '规则已停用' }}</span>
            <button class="outline" type="button" :disabled="writing || (selected.pointArchived && !selected.enabled)" @click="changeRuleEnabled">
              {{ selected.enabled ? '停用规则' : '启用规则' }}
            </button>
          </div>
          <AlarmPointContext v-if="selected" :key="selected.id" :point-id="selected.pointId" :archived="selected.pointArchived" />
          <div v-if="selected" class="controls">
            <select v-model="eventKind" aria-label="历史状态" aria-describedby="event-filter-scope"><option value="">全部状态</option><option v-for="(label,key) in states" :key="key" :value="key">{{label}}</option></select>
            <small id="event-filter-scope" class="sub scope-count">仅筛选已加载事件<template v-if="events.length"> · 显示 {{shownEvents.length}} / 已加载 {{events.length}} 条</template></small>
            <template v-if="activationTime">
              <span>{{ activation ? '关联触发 #'+activation : '尚未加载对应触发记录' }}</span>
              <button class="outline" type="button" @click="select(selected)">全部事件</button>
              <button class="outline" type="button" @click="activePanel?.scrollIntoView({block:'start'})">返回当前报警</button>
            </template>
          </div>
          <div v-if="selected && eventRead" class="alert error workbench-read-error" role="alert">
            <span>{{ eventRead.message }}</span><button type="button" class="text-button" @click="loadEvents(selected.id, eventRead.append)">重试事件</button>
          </div>
          <div v-if="!selected" class="event-empty">
            <svg viewBox="0 0 24 24" width="22" height="22" fill="none" stroke="currentColor" stroke-width="1.5" aria-hidden="true"><rect x="4.5" y="4.5" width="15" height="15" rx="2"/><path d="M8 9h8m-8 3h8m-8 3h5"/></svg>
            <strong>请选择规则</strong>
            <p class="sub">可在规则列表中选择，或从当前报警打开关联事件。</p>
          </div>
          <p v-else-if="!shownEvents.length && !eventRead" class="event-empty sub" role="status">{{loadingEvents?'正在读取事件…':events.length?'当前筛选在已加载事件中无匹配':'暂无事件（当前已加载范围）'}}</p>
          <div v-else-if="shownEvents.length" class="event-table-scroll" role="region" aria-label="事件历史表格" tabindex="0">
            <table class="data-table" aria-label="事件历史">
              <thead><tr><th scope="col">序号</th><th scope="col">状态</th><th scope="col">时间</th><th scope="col">关联激活</th><th scope="col">操作</th></tr></thead>
              <tbody>
                <tr v-for="item in shownEvents" :key="item.sequence">
                  <td>{{ item.sequence }}</td><td><span class="workbench-status" :data-tone="item.kind==='activated'?'warning':item.kind==='recovered'?'normal':'info'">{{ states[item.kind] }}</span><span v-if="item.kind==='activated' && recovered.has(item.sequence)"> · 已恢复</span></td><td><time :datetime="item.occurredAt" :title="item.occurredAt">{{ eventDate(item.occurredAt) }}</time></td><td>{{ item.activationSequence || '—' }}</td>
                  <td><button v-if="item.kind === 'activated' && !acknowledged.has(item.sequence)" class="text-button" type="button" aria-haspopup="dialog" :disabled="!!acking || loadingEvents || !!eventRead" @click="askAck(item)">确认 #{{ item.sequence }}</button><span v-else-if="item.kind === 'activated'">已确认</span><span v-else>{{ item.actor || '—' }}</span></td>
                </tr>
              </tbody>
            </table>
          </div>
          <button v-if="nextEvent && selected" class="outline load-more" type="button" :disabled="loadingEvents || !!acking" @click="loadEvents(selected.id, true)">更多事件</button>
        </section>
      </div>
    </div>
    <AppModal v-if="ackTarget" label="确认报警" size="small" :return-focus="eventHeading" @dismiss="dismissAck">
      <form class="modal-card alarm-ack-card" @submit.prevent="confirmAck">
        <header><h2>确认报警</h2></header>
        <div class="modal-body">
          <p class="alarm-ack-consequence">只确认，不恢复或清除报警。</p>
          <dl class="alarm-ack-details">
            <dt>测点</dt>
            <dd v-if="ackTarget.pointName || ackTarget.pointCode">
              {{ [ackTarget.pointName, ackTarget.pointCode].filter(Boolean).join(' · ') }}
            </dd>
            <dd v-else>测点资料未加载</dd>
            <dt>触发序号</dt><dd>#{{ ackTarget.sequence }}</dd>
            <dt>触发时间</dt><dd><time :datetime="ackTarget.occurredAt">{{ eventDate(ackTarget.occurredAt) }}</time></dd>
            <dt>恢复时间</dt>
            <dd v-if="ackRecovery"><time :datetime="ackRecovery.occurredAt">{{ eventDate(ackRecovery.occurredAt) }}</time></dd>
            <dd v-else>未加载恢复记录</dd>
            <dt>规则类型</dt><dd>{{ labels[ackTarget.comparator] }}</dd>
            <template v-if="(ackTarget.comparator === 'high' || ackTarget.comparator === 'low') && Number.isFinite(ackTarget.threshold)">
              <dt>当前规则阈值（打开时，非触发时配置）</dt><dd>{{ ackTarget.threshold }}</dd>
            </template>
            <template v-else-if="ackTarget.comparator === 'boolean' && typeof ackTarget.target === 'boolean'">
              <dt>当前规则目标（打开时，非触发时配置）</dt><dd>{{ ackTarget.target ? '真' : '假' }}</dd>
            </template>
          </dl>
          <p v-if="acking" role="status">正在确认报警…</p>
          <p v-else-if="!ackCurrent" role="status">此触发记录当前无法确认，请关闭后核对事件。</p>
          <p v-if="ackError" class="alert error" role="alert">{{ ackError }}</p>
        </div>
        <footer>
          <button class="outline" type="button" :disabled="!!acking" autofocus @click="dismissAck">取消</button>
          <button class="primary" type="submit" :disabled="!!acking || !ackCurrent">确认报警</button>
        </footer>
      </form>
    </AppModal>
  </section>
</template>

<style scoped>
.workbench-read-error{display:flex;align-items:baseline;justify-content:space-between;flex-wrap:wrap;gap:6px 10px;margin:0 0 10px;overflow-wrap:anywhere}
.rule-configuration{display:flex;flex-wrap:wrap;align-items:center;justify-content:space-between;gap:6px 10px;padding:7px 9px;border-radius:var(--radius);background:var(--c-panel-2)}
.scope-count{font-variant-numeric:tabular-nums}
.alarm-page { display: grid; gap: 12px; min-width: 0; }
header, .controls { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
header { justify-content: space-between; }
h2, h3, p { margin: 0; }
.controls label { display: grid; gap: 4px; }
.controls + .controls { margin-top: 12px; }
.alarm-workbench { container-type:inline-size; padding:0; }
.alarm-grid { display:grid; grid-template-columns:minmax(13rem,1fr) minmax(0,2.5fr); min-width:0; border-radius:inherit; }
.rule-box,.events-box { min-width:0; padding:14px; }
.rule-box { border-inline-end:1px solid var(--c-line); background:var(--c-panel-2); border-start-start-radius:inherit; border-end-start-radius:inherit; }
.rule-head,.events-box > header { min-height:32px; }
.rule-list { list-style:none; margin:7px 0 0; padding:2px; display:grid; gap:5px; max-height:60vh; overflow:auto; }
.rule-option { display:grid; width:100%; gap:2px; text-align:left; padding:7px 9px; border:1px solid transparent; background:var(--c-panel); border-radius:var(--radius); color:var(--c-text); font-size:12px; line-height:1.45; }
.rule-option:hover { border-color:var(--c-line-strong); }
.rule-option[aria-pressed="true"] { border-color:var(--c-primary); background:var(--c-primary-soft); }
.rule-option:focus-visible,.event-table-scroll:focus-visible { outline:2px solid var(--c-text); outline-offset:-2px; }
.rule-title,.rule-name,.event-selection { overflow-wrap:anywhere; }
.rule-name,.rule-meta { color:var(--c-text-2); }
.rule-meta { display:flex; flex-wrap:wrap; align-items:center; gap:3px 6px; margin-top:3px; }
.severity-tag { display:inline-block; white-space:nowrap; }
.rule-empty { padding:8px 4px; }
.events-box { display:grid; gap:8px; align-content:start; }
.events-box > header h3 { line-height:1.3; }
.event-empty { display:grid; justify-items:center; align-content:center; gap:5px; min-height:118px; padding:12px; border:1px dashed var(--c-line); border-radius:var(--radius); text-align:center; color:var(--c-text-2); }
.event-empty > svg { color:var(--c-muted); }
.event-table-scroll { min-width:0; overflow:auto; border:1px solid var(--c-line); border-radius:var(--radius); }
.events-box table { font-variant-numeric:tabular-nums; }
.alarm-ack-consequence { font-weight: 600; }
.alarm-ack-details { display: grid; grid-template-columns: minmax(0, 2fr) minmax(0, 3fr); gap: 6px 12px; margin: 12px 0 0; overflow-wrap: anywhere; }
.alarm-ack-details dt { color: var(--c-text-2); }
.alarm-ack-details dd { margin: 0; font-variant-numeric: tabular-nums; }
.alarm-ack-card .modal-body > p[role] { margin-block-start: 8px; }

.events-box table :is(time,button) { white-space:nowrap; }
.load-more { justify-self:start; margin-top:6px; }
@container (max-width: 560px) {
  .alarm-grid { grid-template-columns:minmax(0,1fr); }
  .rule-box { border-inline-end:0; border-bottom:1px solid var(--c-line); border-end-start-radius:0; border-start-end-radius:inherit; }
  .rule-list { max-height:28vh; }
}
</style>
