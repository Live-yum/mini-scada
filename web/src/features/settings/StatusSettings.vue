<script setup lang="ts">
import {ref as clockRef,onUnmounted as disposeClock} from 'vue'
const now = clockRef(Date.now())
const freshnessTimer = setInterval(()=>{now.value=Date.now()},5000)
disposeClock(()=>clearInterval(freshnessTimer))
import { computed } from 'vue'
import { useSettingsState } from './systemSettingsState'
import { formatBytes, formatCount, formatDate, formatDurationDays } from './format'
import { zoneLabel } from '../../shared/time/time'
import { configuredTimeZone } from '../../shared/time/timeZone'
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
const gcText: Record<string, string> = {
  reported: '已生成报告', empty: '目录不存在', 'nothing-to-delete': '无候选文件', deferred: '暂缓（存在暂存导入批次）', applied: '已执行删除',
}
const ttl = computed(() => status.value?.ttl ?? null)
const assetGc = computed(() => status.value?.assetGc ?? null)
const originalsGc = computed(() => status.value?.originalsGc ?? null)
const eventQueue = computed(() => status.value?.history.eventQueue ?? null)
const mqtt = computed(() => status.value?.mqtt ?? null)
const mgp = computed(() => status.value?.mgp ?? null)
const engineText: Record<string, string> = { go: '纯 Go（默认）', docker: 'Docker 引擎（已移除）', invalid: '配置无效' }
const isolationText: Record<string, string> = { worker: '受限子进程', inproc: '同进程（仅测试）', invalid: '配置无效' }
function shortDigest(value?: string) { return value ? value.slice(0, 12) + '…' : '—' }
function fontSource(font: { embedded: boolean; error?: string }) { return font.error ? '不可用' : font.embedded ? '内嵌 Noto Sans SC' : '系统字体' }
</script>

<template>
  <div class="settings-section">
    <section class="panel">
      <div class="panel-head">
        <div><h2>系统运行状态</h2><p class="sub">每 15 秒自动刷新；时间按系统配置时区（{{ zoneLabel(configuredTimeZone) }}）显示。诊断只读，不提供修改磁盘/队列/GC 的操作。</p></div>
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
          <div class="status-card"><span>最早待写入时间</span><strong class="status-time">{{ formatDate(status.history.oldestQueuedAt) }}</strong><small>没有待写入记录时显示“—”</small></div>
          <div class="status-card"><span>数据目录磁盘</span><strong>{{ diskText[status.disk.status] ?? '未知' }}</strong><small v-if="status.disk.status !== 'unavailable'">可用 {{ formatBytes(status.disk.availableBytes) }} / {{ formatBytes(status.disk.totalBytes) }}<template v-if="status.disk.usedPercent !== undefined"> · 已使用 {{ status.disk.usedPercent.toFixed(1) }}%</template></small><small v-else>无法读取磁盘容量</small></div>
        </div>
        <p v-if="status.history.status === 'unconfigured'" class="alert warning">历史数据库未配置，待写入数据会在队列容量内保留。</p>
        <p v-else-if="status.history.status === 'unavailable'" class="alert warning">历史数据库不可用，请检查服务；待确认数据仍在队列中。</p>
        <p v-if="status.history.lastWriteFailure" class="alert warning">本次进程最近一次历史补传失败：{{ writeFailureText[status.history.lastWriteFailure.category] ?? '写入流程失败' }}（{{ formatDate(status.history.lastWriteFailure.at) }}）。这不代表当前仍在失败；历史库写入失败可能由网络、权限、数据类型或保留期等原因引起。</p>
      </template>
    </section>

    <div class="settings-grid">
      
    <section v-if="mgp" class="panel">
      <div class="panel-head"><div><h2>MGP 转换能力</h2><p class="sub">当前进程实际使用的转换引擎、隔离方式、转换版本与字体来源；只读诊断，配置通过环境变量管理。</p></div></div>
      <div class="status-grid">
        <div class="status-card"><span>转换引擎</span><strong>{{ engineText[mgp.engine] ?? mgp.engine }}</strong><small v-if="mgp.engineError" class="error-text">{{ mgp.engineError }}</small><small v-else>仅 Go 引擎；docker/Python 转换已移除</small></div>
        <div class="status-card"><span>隔离方式</span><strong>{{ isolationText[mgp.isolation] ?? mgp.isolation }}</strong><small v-if="mgp.isolationError" class="error-text">{{ mgp.isolationError }}</small><small v-else>超时 {{ mgp.worker.timeoutMs }}ms · 内存上限 {{ mgp.worker.memoryMb }} MiB</small></div>
        <div class="status-card"><span>转换版本</span><strong class="status-time">{{ mgp.converterVersion }}</strong><small>写入转换清单 converterVersion</small></div>
        <div class="status-card"><span>随包中文字体</span><strong>{{ mgp.embeddedFont.available ? '可用' : '未包含' }}</strong><small>{{ mgp.embeddedFont.license }} · {{ shortDigest(mgp.embeddedFont.digest) }}</small></div>
      </div>
      <p v-for="issue in mgp.issues ?? []" :key="issue" class="alert warning">{{ issue }}</p>
      <details style="margin-top: 10px">
        <summary>字体解析明细（{{ mgp.fonts.length }} 项）</summary>
        <div class="table-wrap">
          <table>
            <thead><tr><th>字体族</th><th>样式</th><th>来源</th><th>文件</th><th>摘要</th><th>回退</th></tr></thead>
            <tbody>
              <tr v-for="font in mgp.fonts" :key="font.family + '/' + font.style">
                <td>{{ font.family }}</td><td>{{ font.style }}</td><td>{{ fontSource(font) }}</td>
                <td class="mono" style="max-width: 260px; overflow-wrap: anywhere">{{ font.path || '—' }}</td>
                <td class="mono">{{ shortDigest(font.digest) }}</td>
                <td>{{ font.error ? '不可用' : font.fallback ? '是（' + (font.fallbackEmbedded ? '内嵌' : '系统') + '）' : '否' }}</td>
              </tr>
            </tbody>
          </table>
        </div>
      </details>
    </section>
<section class="panel">
        <div class="panel-head"><div><h2>已持久化的计数</h2><p class="sub">这些计数写入配置库。队列满导致的丢弃和事件写入失败可能指向同一事件，请勿相加。</p></div></div>
        <div v-if="status" class="status-grid">
          <div class="status-card"><span>历史队列已满</span><strong>{{ formatCount(status.history.droppedFull) }}</strong><small>未能进入持久队列</small></div>
          <div class="status-card"><span>事件入队拒绝</span><strong>{{ formatCount(status.history.persistedOverflow) }}</strong><small>含重试次数</small></div>
          <div class="status-card"><span>过时代次事件</span><strong>{{ formatCount(status.history.persistedStale) }}</strong><small>已记录至配置库</small></div>
          <div class="status-card"><span>乱序事件</span><strong>{{ formatCount(status.history.persistedReordered) }}</strong><small>已记录至配置库</small></div>
          <div class="status-card"><span>事件写入失败</span><strong>{{ formatCount(status.history.persistedWriteFailed) }}</strong><small>已记录至配置库</small></div>
        </div>
        <p v-else class="sub">状态读取后显示。</p>
      </section>

      <section class="panel">
        <div class="panel-head"><div><h2>当前进程的事件队列</h2><p class="sub">会话计数从本次进程启动开始，可能尚未写入配置库，与持久计数存在重叠，请勿相加；异常退出可能丢失尚未持久化的数据与计数。</p></div></div>
        <div v-if="eventQueue" class="status-grid">
          <div class="status-card"><span>内存排队</span><strong>{{ formatCount(eventQueue.queued) }} / {{ formatCount(eventQueue.capacity) }}</strong><small>当前条数 / 容量</small></div>
          <div class="status-card"><span>本次进程入队拒绝</span><strong>{{ formatCount(eventQueue.sessionOverflow) }}</strong><small>含重试次数</small></div>
          <div class="status-card"><span>本次进程过期</span><strong>{{ formatCount(eventQueue.sessionStale) }}</strong></div>
          <div class="status-card"><span>本次进程乱序</span><strong>{{ formatCount(eventQueue.sessionReordered) }}</strong></div>
          <div class="status-card"><span>本次进程写入失败</span><strong>{{ formatCount(eventQueue.sessionWriteFailed) }}</strong></div>
        </div>
        <p v-else class="sub">当前没有事件队列状态（未启用历史事件队列或读取失败）。</p>
      </section>
    </div>

    <div class="settings-grid">
      <section class="panel">
        <div class="panel-head"><div><h2>IoTDB 保留期与 MQTT 诊断</h2><p class="sub">只读诊断；不会自动修改 IoTDB TTL 或连接限速配置。</p></div></div>
        <dl class="kv settings-kv">
          <dt>TTL 判定</dt><dd>{{ ttl ? (ttlText[ttl.status] ?? '未知') : '未配置历史库，无法读取' }}</dd>
          <dt>期望 / 实际保留期</dt><dd>{{ formatDurationDays(ttl?.expectedTTLms) }} / {{ ttl?.targetTTLms === undefined ? '—' : formatDurationDays(ttl.targetTTLms) }}</dd>
          <dt>TTL 规则数</dt><dd>{{ ttl?.ruleCount === undefined ? '—' : formatCount(ttl.ruleCount) }}</dd>
          <dt>MQTT 限速丢弃</dt><dd>{{ mqtt ? formatCount(mqtt.rateDropped) + '（本次进程）' : '未启用 MQTT 采集器' }}</dd>
          <dt>MQTT 超限连接</dt><dd>{{ mqtt ? formatCount(mqtt.pointsOverLimit) + '（本次进程）' : '未启用 MQTT 采集器' }}</dd>
        </dl>
      </section>

      <section class="panel">
        <div class="panel-head"><div><h2>资源与原件回收（GC）</h2><p class="sub">后台定期运行；状态为服务端最近一次报告，只读。删除失败或缺失引用需运维排查。</p></div></div>
        <div class="gc-report">
          <div class="gc-head"><strong>画面资源回收</strong><span v-if="assetGc" :class="assetGc.status === 'applied' ? 'tag good' : assetGc.status === 'deferred' ? 'tag warn' : 'tag'">{{ gcText[assetGc.status] ?? assetGc.status }}</span><span v-else class="tag">尚无报告</span></div>
          <dl v-if="assetGc" class="kv settings-kv">
            <dt>最近运行</dt><dd>{{ formatDate(assetGc.at) }}</dd>
            <dt>扫描 / 被引用</dt><dd>{{ formatCount(assetGc.files) }} / {{ formatCount(assetGc.referenced) }} 个文件</dd>
            <dt>候选 / 已删除</dt><dd>{{ formatCount(assetGc.candidates) }} / {{ formatCount(assetGc.deleted) }} 个，释放 {{ formatBytes(assetGc.deletedBytes) }}</dd>
            <dt>跳过 / 缺失引用</dt><dd>{{ formatCount(assetGc.skipped) }} / {{ formatCount(assetGc.missingReferenced) }}</dd>
          </dl>
          <p v-else class="sub">尚未运行或已禁用（MINISCADA_ASSET_GC=off）；本页不提供手动触发入口。</p>
        </div>
        <div class="gc-report">
          <div class="gc-head"><strong>导入原件回收</strong><span v-if="originalsGc" :class="originalsGc.status === 'applied' ? 'tag good' : originalsGc.status === 'deferred' ? 'tag warn' : 'tag'">{{ gcText[originalsGc.status] ?? originalsGc.status }}</span><span v-else class="tag">尚无报告</span></div>
          <dl v-if="originalsGc" class="kv settings-kv">
            <dt>最近运行</dt><dd>{{ formatDate(originalsGc.at) }}</dd>
            <dt>扫描 / 被引用</dt><dd>{{ formatCount(originalsGc.files) }} / {{ formatCount(originalsGc.referenced) }} 个文件</dd>
            <dt>候选 / 已删除</dt><dd>{{ formatCount(originalsGc.candidates) }} / {{ formatCount(originalsGc.deleted) }} 个，释放 {{ formatBytes(originalsGc.deletedBytes) }}</dd>
            <dt>跳过 / 缺失文件</dt><dd>{{ formatCount(originalsGc.skipped) }} / {{ formatCount(originalsGc.missing) }}</dd>
          </dl>
          <p v-else class="sub">尚未运行或已禁用（MINISCADA_ORIGINALS_GC=off）；本页不提供手动触发入口。</p>
        </div>
      </section>
    </div>

    <ConnectionEventsPanel />
  </div>
</template>

<style scoped>
.settings-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(400px, 1fr)); gap: 12px; align-items: start; }
.settings-kv { margin-top: 10px; }
.gc-report + .gc-report { margin-top: 14px; padding-top: 12px; border-top: 1px solid var(--c-line); }
.gc-head { display: flex; align-items: center; gap: 8px; }
</style>
