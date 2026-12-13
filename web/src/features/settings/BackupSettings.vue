<script setup lang="ts">
// 备份恢复：只调用既有 /backups API（GET 列表、POST 创建、GET 状态、GET 下载、POST 恢复）。
// 任务列表与状态完全来自服务端；本页不伪造进度或成功状态。
import { computed, onMounted, onUnmounted, reactive, ref } from 'vue'
import { request } from '../../shared/api/client'
import { formatBytes, formatDate } from './format'

interface BackupTask {
  id: string
  status: string
  kind: string
  createdMs: number
  startedMs?: number
  finishedMs?: number
  sizeBytes?: number
  error?: string
  hasIoTDBSnapshot?: boolean
  sourceId?: string
  destination?: string
}
interface BackupList { items: BackupTask[]; total: number }
interface CreatedTask { id: string; status: string; kind: string }

const items = ref<BackupTask[]>([])
const loading = ref(false)
const loaded = ref(false)
const listError = ref('')
const actionBusy = ref(false)
const message = ref('')
const messageKind = ref<'success' | 'error'>('success')
const downloading = ref('')
const restoreTarget = ref<BackupTask | null>(null)
const restoreBusy = ref(false)
const restoreError = ref('')
const restoreForm = reactive({ destination: '', confirmStopped: false })
let active = true
let pending: AbortController | undefined
let downloadController: AbortController | undefined
let pollTimer: ReturnType<typeof setTimeout> | undefined

const running = computed(() => items.value.some(task => task.status === 'queued' || task.status === 'running'))
const statusText: Record<string, string> = { queued: '排队中', running: '运行中', completed: '已完成', failed: '失败' }
const kindText: Record<string, string> = { full: '完整备份', restore: '恢复' }

function statusTag(task: BackupTask) {
  if (task.status === 'completed') return 'tag good'
  if (task.status === 'failed') return 'tag bad'
  if (task.status === 'running') return 'tag warn'
  return 'tag'
}
function setMessage(kind: 'success' | 'error', text: string) { messageKind.value = kind; message.value = text }
function clearMessage() { message.value = '' }
function formatSize(task: BackupTask) { return task.sizeBytes ? formatBytes(task.sizeBytes) : '—' }
function durationText(task: BackupTask) {
  if (!task.startedMs) return '—'
  const end = task.finishedMs ?? Date.now()
  const seconds = Math.max(0, Math.round((end - task.startedMs) / 1000))
  return seconds >= 60 ? `${Math.floor(seconds / 60)} 分 ${seconds % 60} 秒` : `${seconds} 秒`
}

function schedulePoll(delay = 3000) {
  if (!active) return
  if (pollTimer) clearTimeout(pollTimer)
  pollTimer = setTimeout(async () => {
    if (!active) return
    await loadList()
    if (active && running.value) schedulePoll(3000)
  }, delay)
}

async function loadList(): Promise<void> {
  if (loading.value) return
  loading.value = true
  const controller = new AbortController()
  pending = controller
  const timeout = setTimeout(() => controller.abort(), 10000)
  try {
    const data = await request<BackupList>('/backups', 'GET', undefined, controller.signal)
    if (!active) return
    if (!data || !Array.isArray(data.items)) throw Error('备份任务响应无效')
    items.value = data.items
      .filter(task => task && typeof task.id === 'string' && typeof task.createdMs === 'number')
      .sort((a, b) => b.createdMs - a.createdMs)
    loaded.value = true
    listError.value = ''
    if (running.value) schedulePoll(3000)
  } catch (e) {
    if (active) listError.value = controller.signal.aborted ? '读取备份任务超时' : e instanceof Error ? e.message : '读取备份任务失败'
  } finally {
    clearTimeout(timeout)
    if (pending === controller) pending = undefined
    if (active) loading.value = false
  }
}

async function createBackup(): Promise<void> {
  if (actionBusy.value) return
  actionBusy.value = true
  clearMessage()
  try {
    const data = await request<CreatedTask>('/backups', 'POST', { kind: 'full' })
    if (!active) return
    if (!data || !/^[0-9a-f]{32}$/.test(data.id)) throw Error('创建备份响应无效')
    setMessage('success', `备份任务已创建（${data.id.slice(0, 8)}…，状态：${statusText[data.status] ?? data.status}）。请等待服务端状态变为“已完成”后再下载；本页不会把排队/运行误报为成功。`)
    await loadList()
    schedulePoll(1000)
  } catch (e) {
    if (active) setMessage('error', e instanceof Error ? e.message : '创建备份失败')
  } finally {
    if (active) actionBusy.value = false
  }
}

// 下载接口是 GET /backups/:id/download；api.ts 的 download() 仅支持 POST，
// 因此这里直接使用同源 GET（服务端仅对非 GET 方法要求 CSRF 令牌）。
async function downloadBackup(task: BackupTask): Promise<void> {
  if (downloading.value) return
  if (task.status !== 'completed') { setMessage('error', '备份任务尚未完成，不能下载'); return }
  clearMessage()
  downloading.value = task.id
  const controller = new AbortController()
  downloadController = controller
  const timeout = setTimeout(() => controller.abort(), 120000)
  try {
    const response = await fetch(`/api/v1/backups/${encodeURIComponent(task.id)}/download`, { signal: controller.signal, credentials: 'same-origin' })
    if (!active || controller.signal.aborted) return
    if (!response.ok) {
      let text = `下载失败（HTTP ${response.status}）`
      try { const body = await response.json(); if (body?.error?.message) text = body.error.message } catch { /* 响应不是 JSON 时保留状态码 */ }
      throw Error(text)
    }
    const type = (response.headers.get('content-type') || '').toLowerCase()
    if (!type.includes('application/zip')) throw Error('备份下载响应不是 ZIP 归档')
    const blob = await response.blob()
    if (!active || controller.signal.aborted) return
    if (!blob.size) throw Error('备份归档为空')
    const url = URL.createObjectURL(blob)
    const link = document.createElement('a')
    try {
      link.href = url
      link.download = `backup-${task.id}.zip`
      link.click()
    } finally {
      setTimeout(() => URL.revokeObjectURL(url), 1000)
    }
    setMessage('success', '已发起备份归档下载；归档内含配置库与资源/导入原件，请妥善保管。')
  } catch (e) {
    if (active) setMessage('error', controller.signal.aborted ? '下载超时或已取消' : e instanceof Error ? e.message : '下载备份失败')
  } finally {
    clearTimeout(timeout)
    if (downloadController === controller) downloadController = undefined
    if (active) downloading.value = ''
  }
}

function openRestore(task: BackupTask) {
  if (task.status !== 'completed' || task.kind !== 'full') { setMessage('error', '只能恢复已完成的完整备份任务'); return }
  clearMessage()
  restoreError.value = ''
  restoreForm.destination = ''
  restoreForm.confirmStopped = false
  restoreTarget.value = task
}
function closeRestore() {
  if (restoreBusy.value) return
  restoreTarget.value = null
  restoreError.value = ''
}
async function submitRestore(): Promise<void> {
  const target = restoreTarget.value
  if (!target || restoreBusy.value) return
  restoreError.value = ''
  const destination = restoreForm.destination.trim()
  if (!destination) { restoreError.value = '恢复目标目录必填'; return }
  if (!restoreForm.confirmStopped) { restoreError.value = '必须确认应用与 IoTDB 已停止后才能恢复'; return }
  restoreBusy.value = true
  try {
    const data = await request<CreatedTask>(`/backups/${encodeURIComponent(target.id)}/restore`, 'POST', { destination, confirmStopped: true })
    if (!active) return
    if (!data || !/^[0-9a-f]{32}$/.test(data.id)) throw Error('恢复任务响应无效')
    setMessage('success', `恢复任务已创建（${data.id.slice(0, 8)}…，状态：${statusText[data.status] ?? data.status}）。恢复输出写入新目录，不会覆盖当前数据；请按限制说明人工核验后再切换。`)
    restoreTarget.value = null
    await loadList()
    schedulePoll(1000)
  } catch (e) {
    if (active) restoreError.value = e instanceof Error ? e.message : '创建恢复任务失败'
  } finally {
    if (active) restoreBusy.value = false
  }
}

onMounted(() => { void loadList() })
onUnmounted(() => {
  active = false
  if (pollTimer) clearTimeout(pollTimer)
  pending?.abort()
  downloadController?.abort()
})
</script>

<template>
  <div class="settings-section">
    <section class="panel">
      <div class="panel-head">
        <div>
          <h2>在线备份任务</h2>
          <p class="sub">创建 SQLite 配置库 + 画面资源 + 导入原件的在线归档（VACUUM INTO）。任务列表与状态完全来自 GET /backups；运行中任务每 3 秒轮询，页面不会伪造完成或进度百分比。</p>
        </div>
        <div class="panel-tools">
          <span v-if="running" class="tag warn">运行中，自动刷新</span>
          <button class="outline" :disabled="loading" @click="loadList">{{ loading ? '读取中…' : '刷新列表' }}</button>
          <button class="primary" :disabled="actionBusy" @click="createBackup">{{ actionBusy ? '创建中…' : '创建完整备份' }}</button>
        </div>
      </div>
      <p v-if="listError" class="alert error" role="alert">{{ listError }}<template v-if="loaded">；下方仍为上次成功读取的任务。</template></p>
      <p v-if="message" class="alert" :class="messageKind === 'error' ? 'error' : 'success'" role="alert">{{ message }}</p>
      <p class="sub">备份过程不停止采集；任务在服务端后台执行。请以“已完成”状态作为可下载条件。</p>
      <div class="table-wrap">
        <table>
          <thead><tr><th>任务 ID</th><th>类型</th><th>状态</th><th>创建时间</th><th>耗时</th><th>大小</th><th>IoTDB 快照</th><th>操作</th></tr></thead>
          <tbody>
            <tr v-for="task in items" :key="task.id">
              <td><code>{{ task.id.slice(0, 8) }}…</code></td>
              <td>{{ kindText[task.kind] ?? task.kind }}<template v-if="task.kind === 'restore'">（源 {{ (task.sourceId ?? '').slice(0, 8) }}…）</template></td>
              <td><span :class="statusTag(task)">{{ statusText[task.status] ?? task.status }}</span><p v-if="task.error" class="sub task-error">{{ task.error }}</p></td>
              <td>{{ formatDate(new Date(task.createdMs)) }}</td>
              <td>{{ durationText(task) }}</td>
              <td>{{ formatSize(task) }}</td>
              <td>{{ task.kind === 'full' ? (task.hasIoTDBSnapshot ? '含 IoTDB 快照' : '不含 IoTDB 历史') : '—' }}</td>
              <td class="task-actions">
                <button v-if="task.kind === 'full'" type="button" class="text-button" :disabled="task.status !== 'completed' || !!downloading" @click="downloadBackup(task)">{{ downloading === task.id ? '下载中…' : '下载 ZIP' }}</button>
                <button v-if="task.kind === 'full'" type="button" class="text-button" :disabled="task.status !== 'completed'" @click="openRestore(task)">恢复到新目录</button>
                <span v-if="task.kind === 'restore' && task.destination" class="sub">目标：{{ task.destination }}</span>
              </td>
            </tr>
            <tr v-if="!items.length"><td colspan="8" class="empty">{{ loading ? '正在读取…' : '本服务进程尚未创建备份任务（任务列表在进程内存中，重启后清空；磁盘归档不会自动列出）' }}</td></tr>
          </tbody>
        </table>
      </div>
      <p class="sub">任务记录最多保留最近 20 个；列表只包含本进程创建的任务，历史归档文件需在数据目录 backups/ 下由运维管理。</p>
    </section>

    <section class="panel">
      <div class="panel-head"><div><h2>能力范围与限制</h2><p class="sub">已实现与未实现能力逐项标注；恢复是危险操作，需停止服务并人工核验。</p></div></div>
      <dl class="kv settings-kv">
        <dt>已实现</dt><dd>创建完整备份、查询任务状态（排队/运行/完成/失败）、下载 ZIP、恢复到新目录（需确认应用与 IoTDB 已停止）。</dd>
        <dt>归档内容</dt><dd>SQLite 配置库、画面资源、导入原件（若目录存在）；不包含 IoTDB 历史快照，主密钥与 IoTDB 密码不写入归档，需另行安全保管。</dd>
        <dt>任务列表</dt><dd>保存在服务进程内存中，重启后清空；最多保留最近 20 个任务记录；磁盘上的归档文件不会自动列出。</dd>
        <dt>恢复限制</dt><dd>目标目录必须不存在且不能位于当前数据目录内；恢复只解包到新目录，不会自动替换当前数据、不会重启服务；IoTDB 历史需按官方流程单独恢复；SQLite、资源与 IoTDB 之间没有跨库事务。</dd>
        <dt>未实现</dt><dd>定时/计划备份、归档删除与清理、备份上传、恢复自动应用、IoTDB 快照制作、跨卷与生产停机演练自动化。</dd>
      </dl>
    </section>

    <div v-if="restoreTarget" class="modal-mask" role="dialog" aria-modal="true" aria-label="恢复备份到新目录">
      <div class="modal-card">
        <header><h2>恢复备份到新目录（危险操作）</h2><button type="button" class="text-button" :disabled="restoreBusy" @click="closeRestore">关闭</button></header>
        <div class="modal-body">
          <p class="alert warning">恢复会解包归档到新目录。请先停止应用与 IoTDB，并确认目标目录不存在且不在当前数据目录内；恢复不会自动应用或覆盖现有数据。</p>
          <dl class="kv settings-kv">
            <dt>备份任务</dt><dd><code>{{ restoreTarget.id }}</code></dd>
            <dt>创建时间 / 大小</dt><dd>{{ formatDate(new Date(restoreTarget.createdMs)) }} · {{ formatSize(restoreTarget) }}</dd>
            <dt>IoTDB 历史</dt><dd>{{ restoreTarget.hasIoTDBSnapshot ? '归档含 IoTDB 快照目录，仍需按官方流程恢复' : '归档不含 IoTDB 历史快照，历史数据需单独恢复' }}</dd>
          </dl>
          <div class="form-grid">
            <label class="span-2">恢复目标目录（必须不存在，且不在当前数据目录内）<input v-model.trim="restoreForm.destination" maxlength="1024" placeholder="D:\restore\mini-scada-20261209" :disabled="restoreBusy"></label>
          </div>
          <label class="confirm-line"><input v-model="restoreForm.confirmStopped" type="checkbox" :disabled="restoreBusy"> 我已停止应用与 IoTDB，并理解恢复输出需要人工核验后才能切换使用</label>
          <p v-if="restoreError" class="alert error" role="alert">{{ restoreError }}</p>
        </div>
        <footer>
          <button type="button" class="outline" :disabled="restoreBusy" @click="closeRestore">取消</button>
          <button type="button" class="danger" :disabled="restoreBusy || !restoreForm.confirmStopped || !restoreForm.destination.trim()" @click="submitRestore">{{ restoreBusy ? '提交中…' : '确认恢复' }}</button>
        </footer>
      </div>
    </div>
  </div>
</template>

<style scoped>
.settings-kv { margin-top: 10px; }
.task-error { margin-top: 2px; overflow-wrap: anywhere; }
.task-actions { white-space: nowrap; }
.task-actions .text-button + .text-button { margin-left: 8px; }
.confirm-line { display: flex; align-items: flex-start; gap: 8px; margin-top: 14px; font-size: 12.5px; color: var(--c-text-2); }
.confirm-line input { margin-top: 3px; }
</style>