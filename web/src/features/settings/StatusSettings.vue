<script setup lang="ts">
import {ref as clockRef,onUnmounted as disposeClock} from 'vue'
const now = clockRef(Date.now())
const freshnessTimer = setInterval(()=>{now.value=Date.now()},5000)
disposeClock(()=>clearInterval(freshnessTimer))
import { computed } from 'vue'
import { useSettingsState } from './systemSettingsState'
import { formatBytes, formatCount, formatDate, formatDurationDays } from './format'
import ConnectionEventsPanel from './ConnectionEventsPanel.vue'

const { status, loading, readError, updatedAt, refresh } = useSettingsState()

const historyText: Record<string, string> = { available: '可连接', unavailable: '不可用', unconfigured: '未配置', checking: '探测进行中' }
const diskText: Record<string, string> = { normal: '正常', warning: '空间紧张', critical: '空间严重不足', unavailable: '不可用' }
const writeFailureText: Record<string, string> = {
  queue_read: '读取本地队列失败', sink_write: '写入历史库失败', queue_ack: '确认本地队列失败', other: '写入流程失败',
}
const ttlText: Record<string, string> = {
  matching: '与配置一致', custom: '与配置不同', unconfigured: '未显式配置', unavailable: '无法读取',
}
const ttl = computed(() => status.value?.ttl ?? null)
const mqtt = computed(() => status.value?.mqtt ?? null)
const alarms = computed(() => status.value?.alarms ?? null)
const timing = computed(() => alarms.value?.timing)
const latency = (us:number) => Number.isSafeInteger(us) && us >= 0 ? (us / 1000).toFixed(3) + ' ms' : '—'
const eventQueue = computed(() => status.value?.history.eventQueue ?? null)
const queueCounters = computed(() => {
  const values = eventQueue.value
  return values ? [
    { label: '入队拒绝', value: values.sessionOverflow, note: '含重试次数' },
    { label: '过期事件', value: values.sessionStale },
    { label: '乱序事件', value: values.sessionReordered },
    { label: '写入失败', value: values.sessionWriteFailed },
  ] : []
})

const historyStages = computed(() => {
  const data = eventQueue.value?.timing
  const outbox = status.value?.history.outboxTiming
  if (!data && !outbox) return []
  return [
    { label: '源时间至接收', value: data?.sourceToReceive },
    { label: '事件排队', value: data?.wait },
    { label: '采样处理', value: data?.sampler },
    { label: '历史库写入', value: outbox?.sink },
    { label: '本地确认', value: outbox?.ack },
  ]
})
</script>

<template>
  <div class="settings-section">
    <section class="panel">
      <div class="panel-head">
        <div><h2>系统运行状态</h2><p class="sub">每 15 秒自动刷新</p></div>
        <div class="panel-tools">
          <span v-if="updatedAt" class="sub">上次读取 {{ formatDate(updatedAt) }}</span>
          <button class="outline" :disabled="loading" @click="refresh">{{ loading ? '读取中…' : '刷新状态' }}</button>
        </div>
      </div>
      <p v-if="updatedAt && now-updatedAt.getTime()>45000" class="alert warning" role="status">状态已超过 45 秒未更新，请刷新核实。</p>
      <p v-if="readError" class="alert error" role="alert">{{ readError }}<template v-if="status">；下方为上次成功读取的状态。</template></p>
      <p v-if="!status && !readError" class="sub">正在读取状态…</p>
      <template v-if="status">
        <div class="status-grid">
          <div class="status-card"><span>历史数据库</span><strong>{{ historyText[status.history.status] ?? '未知' }}</strong><small>只读连接探测</small></div>
          <div class="status-card"><span>待写入历史</span><strong>{{ formatCount(status.history.queueRows) }} 条</strong><small>{{ formatBytes(status.history.queueBytes) }}</small></div>
          <div class="status-card"><span>最早待写入时间</span><strong class="status-time">{{ formatDate(status.history.oldestQueuedAt) }}</strong></div>
          <div class="status-card"><span>数据目录磁盘</span><strong>{{ diskText[status.disk.status] ?? '未知' }}</strong><small v-if="status.disk.status !== 'unavailable'">可用 {{ formatBytes(status.disk.availableBytes) }} / {{ formatBytes(status.disk.totalBytes) }}<template v-if="status.disk.usedPercent !== undefined"> · 已使用 {{ status.disk.usedPercent.toFixed(1) }}%</template></small><small v-else>无法读取磁盘容量</small></div>
        </div>
        <p v-if="status.history.status === 'unconfigured'" class="alert warning">历史数据库未配置，待写入数据会在队列容量内保留。</p>
        <p v-else-if="status.history.status === 'unavailable'" class="alert warning">历史数据库不可用，请检查服务；待确认数据仍在队列中。</p>
        <p v-if="status.history.lastWriteFailure" class="alert warning">本次进程最近一次历史补传失败：{{ writeFailureText[status.history.lastWriteFailure.category] ?? '写入流程失败' }}（{{ formatDate(status.history.lastWriteFailure.at) }}）。这不代表当前仍在失败；历史库写入失败可能由网络、权限、数据类型或保留期等原因引起。</p>
      </template>
    </section>

    <div class="settings-grid">
      <section class="panel event-queue" aria-labelledby="event-queue-title">
        <div class="panel-head"><div><h2 id="event-queue-title">当前进程的事件队列</h2><p class="sub">自本次启动以来</p></div></div>
        <template v-if="eventQueue">
          <div class="event-queue-overview">
            <div>
              <span class="event-queue-label">内存排队</span>
              <div class="event-queue-count"><strong>{{ formatCount(eventQueue.queued) }}</strong><span>/ {{ formatCount(eventQueue.capacity) }} 条</span></div>
            </div>
            <meter v-if="eventQueue.capacity > 0" class="event-queue-meter" aria-label="内存队列占用" :min="0" :max="eventQueue.capacity" :value="eventQueue.queued" :aria-valuetext="formatCount(eventQueue.queued) + ' 条，容量 ' + formatCount(eventQueue.capacity) + ' 条'"></meter>
          </div>
          <dl class="event-queue-counters">
            <div v-for="item in queueCounters" :key="item.label" class="event-queue-metric" :data-nonzero="item.value > 0">
              <dt>{{ item.label }}</dt>
              <dd><strong>{{ formatCount(item.value) }}</strong><small v-if="item.note">{{ item.note }}</small></dd>
            </div>
          </dl>
        </template>
        <p v-else class="sub">当前没有事件队列状态（未启用历史事件队列或读取失败）。</p>
      </section>
      <section v-if="historyStages.length" class="panel" aria-label="历史处理耗时">
        <div class="panel-head"><div><h2>历史处理耗时</h2></div></div>
        <p class="sub">按事件或批次分别统计，包含失败尝试。每段最近最多 256 条，P95 不可相加。</p>
        <dl class="kv settings-kv">
          <template v-for="stage in historyStages" :key="stage.label">
            <dt>{{ stage.label }}</dt>
            <dd v-if="stage.value && stage.value.samples > 0">P95 {{ latency(stage.value.p95Us) }}，最大 {{ latency(stage.value.maxUs) }}（{{ formatCount(stage.value.samples) }} 条）</dd>
            <dd v-else>暂无样本</dd>
          </template>
        </dl>
        <p v-if="eventQueue?.timing" class="sub">本次启动后，{{ formatCount(eventQueue.timing.sourceSkipped) }} 条事件因无有效源时间或时钟偏差未计入首段。</p>
      </section>
      <section class="panel">
        <div class="panel-head"><div><h2>IoTDB 保留期与 MQTT 诊断</h2></div></div>
        <dl class="kv settings-kv">
          <dt>TTL 判定</dt><dd>{{ ttl ? (ttlText[ttl.status] ?? '未知') : '未配置历史库，无法读取' }}</dd>
          <dt>期望 / 实际保留期</dt><dd>{{ formatDurationDays(ttl?.expectedTTLms) }} / {{ ttl?.targetTTLms === undefined ? '—' : formatDurationDays(ttl.targetTTLms) }}</dd>
          <dt>TTL 规则数</dt><dd>{{ ttl?.ruleCount === undefined ? '—' : formatCount(ttl.ruleCount) }}</dd>
          <dt>MQTT 限速丢弃</dt><dd>{{ mqtt ? formatCount(mqtt.rateDropped) + '（本次进程）' : '未启用 MQTT 采集器' }}</dd>
          <dt>MQTT 超限连接</dt><dd>{{ mqtt ? formatCount(mqtt.pointsOverLimit) + '（本次进程）' : '未启用 MQTT 采集器' }}</dd>
        </dl>
      </section>

    </div>

    <section v-if="alarms" class="panel" aria-label="报警处理耗时">
      <div class="panel-head"><div><h2>报警处理</h2><p class="sub">拒绝与写入失败按本次进程累计。耗时仅统计处理完成的观察，不代表未完成队列。</p></div></div>
      <div class="status-grid queue-grid">
        <div class="status-card"><span>当前排队</span><strong>{{ formatCount(alarms.queued) }}<template v-if="alarms.capacity"> / {{ formatCount(alarms.capacity) }}</template></strong></div>
        <div class="status-card"><span>入队拒绝</span><strong>{{ formatCount(alarms.dropped) }}</strong></div>
        <div class="status-card"><span>写入失败次数</span><strong>{{ formatCount(alarms.writeFailures) }}</strong><small>含重试</small></div>
      </div>
      <p v-if="alarms.dropped" class="alert warning">有报警观察未入队，数据连续性已中断。请核对采集负载、数据库及事件记录。</p>
      <template v-if="timing && timing.samples > 0">
        <p class="sub">最近 {{ formatCount(timing.samples) }} 条已完成观察，最多 {{ formatCount(timing.window) }} 条。各段 P95 单独计算，不可相加。</p>
        <dl class="kv settings-kv">
          <dt>排队 P95</dt><dd>{{ latency(timing.queueP95Us) }}</dd>
          <dt>处理 P95（含重试）</dt><dd>{{ latency(timing.serviceP95Us) }}</dd>
          <dt>入队至完成 P95</dt><dd>{{ latency(timing.totalP95Us) }}</dd>
          <dt>入队至完成最大值</dt><dd>{{ latency(timing.totalMaxUs) }}</dd>
        </dl>
      </template>
      <p v-else class="sub">暂无已完成的报警耗时统计。</p>
    </section>

    <ConnectionEventsPanel />
  </div>
</template>


<style scoped>
.event-queue{container:history-queue / inline-size}
.event-queue-overview{display:grid;grid-template-columns:max-content minmax(0,1fr);gap:10px 20px;align-items:center;padding:10px 12px;border:1px solid var(--c-line);border-radius:var(--radius);background:var(--c-panel-2)}
.event-queue-label,.event-queue-metric dt{color:var(--c-text-2);font-size:12px}
.event-queue-count{display:flex;align-items:baseline;gap:6px;flex-wrap:wrap;line-height:1.2;font-variant-numeric:tabular-nums}
.event-queue-count strong{font-size:26px;color:var(--c-text)}
.event-queue-count span{color:var(--c-muted);font-size:12px;white-space:nowrap}
.event-queue-meter{appearance:none;width:100%;min-width:0;height:8px;border:0;border-radius:var(--radius);background:var(--c-line)}
.event-queue-meter::-webkit-meter-bar{height:8px;background:var(--c-line);border:0;border-radius:var(--radius)}
.event-queue-meter::-webkit-meter-optimum-value{background:var(--c-primary);border-radius:var(--radius)}
.event-queue-meter::-moz-meter-bar{background:var(--c-primary);border-radius:var(--radius)}
.event-queue-counters{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,118px),1fr));gap:8px;margin:10px 0 0}
.event-queue-metric{min-width:0;padding:8px 10px;border:1px solid var(--c-line);border-radius:var(--radius);background:var(--c-panel)}
.event-queue-metric dd{display:flex;align-items:baseline;flex-wrap:wrap;gap:3px 6px;margin:3px 0 0;font-variant-numeric:tabular-nums}
.event-queue-metric strong{color:var(--c-text);font-size:17px;overflow-wrap:anywhere}
.event-queue-metric small{color:var(--c-muted);font-size:11px}
.event-queue-metric[data-nonzero="true"] strong{color:var(--c-warn)}
@container history-queue (max-width: 280px){
 .event-queue-overview{grid-template-columns:minmax(0,1fr)}
}
</style>
