<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { download, request } from '../../../shared/api/client'
import { formatInZone } from '../../../shared/time/time'
import { configuredTimeZone } from '../../../shared/time/timeZone'
import {validateAuditPage, type AuditItem, type AuditPage} from '../auditPage'

const items = ref<AuditItem[]>([]), next = ref<string | null>(null), busy = ref(false), loaded = ref(false), error = ref('')
const current = ref<string | null>(null), previous = ref<(string | null)[]>([])
const filter = ref('')
const scopeID=ref(''), outcome=ref('')
const scopeQuery=ref('')
const scopeDraft = computed(() => {
 const params = new URLSearchParams()
 if (scopeID.value.trim()) params.set('objectId', scopeID.value.trim())
 if (outcome.value) params.set('outcome', outcome.value)
 return params.size ? '&' + params.toString() : ''
})
const appliedScope = computed(() => {
 const params = new URLSearchParams(scopeQuery.value.replace(/^&/, ''))
 return [params.get('objectId') ? '对象 ' + params.get('objectId') : '', params.get('outcome') ? outcomeText(params.get('outcome')!) : ''].filter(Boolean).join('，') || '全部对象及结果'
})
async function applyScope(){
 const query=scopeDraft.value
 if(await load(null,query)){scopeQuery.value=query;previous.value=[]}
}
const visibleRows = computed(() => {
  const term = filter.value.trim().toLowerCase()
  if (!term) return items.value
  return items.value.filter(i => [formatTime(i.timeMs),lookup(names,i.action),lookup(objectNames,i.objectType),i.objectId,outcomeText(i.outcome)]
    .some(value => value?.toLowerCase().includes(term)))
})
const exporting = ref(false), exportError = ref(''), exportNotice = ref('')
let active = true
let pending: AbortController | undefined
let exportPending: AbortController | undefined
const names: Record<string, string> = {
  password_change:'修改管理员密码', audit_export:'导出操作记录', connection_create:'创建连接', connection_edit:'修改连接', connection_credentials:'修改连接凭据', connection_delete:'删除连接', connection_start:'启动连接', connection_stop:'停止连接',
  simulator_create:'批量创建仿真点', opcua_point_import:'导入 OPC UA 点位', point_create:'创建测点', point_edit:'修改测点', point_archive:'归档测点', point_batch:'批量修改测点', point_import_commit:'提交测点导入',
  screen_create:'创建画面', screen_save:'保存画面草稿', screen_publish:'发布画面', screen_unpublish:'取消发布画面', screen_restore:'恢复画面草稿', screen_binding_add:'添加画面绑定', screen_binding_remove:'移除画面绑定', asset_add:'添加画面资源',
  trend_group_create:'创建趋势组', trend_group_update:'修改趋势组', trend_group_delete:'删除趋势组',
  screen_import_zip:'导入画面 ZIP', screen_import_stage:'暂存画面导入', screen_import_commit:'提交画面导入', screen_import_cancel:'取消画面导入',
  connection_restart:'重启连接', connection_test:'测试连接', connection_duplicate:'复制连接', point_import_preview:'预览测点导入',
  settings_update:'修改系统设置', settings_test:'测试依赖连接', backup_create:'创建备份', backup_restore:'恢复备份',
  screen_delete:'删除画面', screen_duplicate:'复制画面', folder_create:'创建画面文件夹', folder_edit:'修改画面文件夹', folder_delete:'删除画面文件夹',
  view_token_create:'创建只读令牌', view_token_revoke:'吊销只读令牌', screen_import_mapping:'确认导入候选映射',
  screen_import_screen_cancel:'取消单画面导入', screen_import_screen_retry:'重试单画面导入', screen_version_import:'回导画面版本 ZIP',
}
const objectNames: Record<string, string> = {admin: '管理员', connection: '连接', point: '测点', screen: '画面', trend_group:'趋势组', import: '导入批次', folder: '画面文件夹', settings: '系统设置', backup: '备份', other: '其他'}
function lookup(table: Record<string, string>, key: string) { return Object.prototype.hasOwnProperty.call(table, key) ? table[key] : '其他' }
// 审计时间是 UTC 瞬间；按系统配置时区显示。
function formatTime(value: number) { return formatInZone(value, configuredTimeZone.value) }
function outcomeText(value: string) { return value === 'success' ? '成功' : value === 'failed' ? '失败' : '未知' }
function outcomeTag(value: string) { return value === 'success' ? 'tag good' : value === 'failed' ? 'tag bad' : 'tag' }
async function load(cursor: string | null, scope=scopeQuery.value) {
  if (busy.value) return false
  busy.value = true
  const controller = new AbortController(); pending = controller
  const timeout = setTimeout(() => controller.abort(), 10000)
  try {
    const data = validateAuditPage(await request<AuditPage>(`/audit?limit=50${scope}${cursor === null ? '' : `&before=${encodeURIComponent(cursor)}`}`, 'GET', undefined, controller.signal), cursor)
    if (!active) return false
    items.value = data.items; next.value = data.nextBefore; current.value = cursor; loaded.value = true; error.value = ''
    return true
  } catch (e) {
    if (active) error.value = controller.signal.aborted ? '读取审计记录超时' : e instanceof Error ? e.message : '读取审计记录失败'
    return false
  } finally {
    clearTimeout(timeout)
    if (pending === controller) pending = undefined
    if (active) busy.value = false
  }
}
async function older() { const cursor = next.value, prior = current.value; if (cursor !== null && await load(cursor)) previous.value.push(prior) }
async function newer() { const cursor = previous.value[previous.value.length - 1]; if (previous.value.length && await load(cursor ?? null)) previous.value.pop() }
async function refresh() { if (await load(null)) previous.value = [] }
async function exportAudit() {
  if (exporting.value) return
  const controller = new AbortController(), timeout = setTimeout(() => controller.abort(), 30000)
  exportPending = controller; exporting.value = true; exportError.value = ''; exportNotice.value = ''
  try {
    const blob = await download('/audit/export', {}, controller.signal)
    if (!active || controller.signal.aborted) return
    if (blob.type.split(';')[0] !== 'text/csv' || blob.size === 0 || blob.size > 2 * 1024 * 1024) throw Error('操作记录导出响应无效')
    const url = URL.createObjectURL(blob), link = document.createElement('a')
    try { link.href = url; link.download = 'audit.csv'; link.click() } finally { setTimeout(() => URL.revokeObjectURL(url), 1000) }
    exportNotice.value = '已发起操作记录下载；更早记录可能已滚动删除或超出导出上限。'
  } catch (e) {
    if (active) exportError.value = controller.signal.aborted ? '导出超时或已取消' : e instanceof Error ? e.message : '导出失败'
  } finally {
    clearTimeout(timeout)
    if (exportPending === controller) { exportPending = undefined; if (active) exporting.value = false }
  }
}
onMounted(refresh)
onUnmounted(() => { active = false; pending?.abort(); exportPending?.abort() })
</script>

<template>
  <section class="panel audit-log">
    <div class="panel-head">
      <div>
        <h2>管理操作记录</h2>
        <p class="sub">最近 10,000 条管理操作，可能不含写入失败的记录。</p>
      </div>
      <div class="panel-tools">
        <button class="outline" :disabled="busy" @click="refresh">{{ busy ? '读取中…' : '刷新' }}</button>
        <button type="button" class="outline" :disabled="exporting" @click="exportAudit">{{ exporting ? '正在导出…' : '导出操作记录 CSV' }}</button>
      </div>
    </div>
    <p v-if="exportError" class="alert error" role="alert">{{ exportError }}</p>
    <p v-if="exportNotice" class="sub" role="status">{{ exportNotice }}</p>
    <p v-if="error" class="alert error" role="alert">{{ error }}<template v-if="loaded">；下方仍为上次成功读取的记录。</template></p>
    <p v-if="busy && loaded" class="sub">正在读取；当前仍显示上次成功读取的记录。</p>

    <form class="filters" @submit.prevent="applyScope">
      <input v-model.trim="scopeID" :disabled="busy" aria-label="对象标识" placeholder="完整对象 ID" maxlength="32" pattern="[a-f0-9]{32}">
      <select v-model="outcome" :disabled="busy" aria-label="操作结果"><option value="">全部结果</option><option value="success">成功</option><option value="failed">失败</option></select>
      <button :disabled="busy" class="outline">跨页查询</button>
      <button :disabled="busy" type="button" class="text-button" @click="scopeID=outcome=filter='';applyScope()">重置</button>
    </form>
    <p v-if="loaded" class="sub applied-scope" role="status">当前结果：{{ appliedScope }}。<template v-if="scopeDraft !== scopeQuery">输入的筛选条件尚未应用。</template></p>
    <div class="filters"><input v-model="filter" type="search" aria-label="筛选本页操作记录" placeholder="操作、对象、时间或结果">
      <span class="sub">本页匹配 {{visibleRows.length}} 条 · CSV 导出不限于当前页，不受筛选影响</span>
    </div>
    <div class="table-wrap">
      <table>
        <thead><tr><th>北京时间</th><th>操作</th><th>对象类型</th><th>对象 ID</th><th>接口结果</th></tr></thead>
        <tbody>
          <tr v-for="item in visibleRows" :key="item.id">
            <td>{{ formatTime(item.timeMs) }}</td>
            <td>{{ lookup(names, item.action) }}</td>
            <td>{{ lookup(objectNames, item.objectType) }}</td>
            <td><code v-if="item.objectId">{{ item.objectId }}</code><template v-else>—</template></td>
            <td><span :class="outcomeTag(item.outcome)">{{ outcomeText(item.outcome) }}</span></td>
          </tr>
          <tr v-if="!visibleRows.length"><td colspan="5" class="empty">{{ busy ? '正在读取…' : error && !loaded ? '读取失败' : items.length && filter.trim() ? '本页无匹配记录' : loaded ? '当前范围暂无记录' : '尚未读取记录' }}</td></tr>
        </tbody>
      </table>
    </div>
    <div class="pager">
      <span>{{ loaded ? `本页 ${items.length} 条` : '' }}</span>
      <button class="outline" :disabled="busy || !previous.length" @click="newer">较新记录</button>
      <button class="outline" :disabled="busy || next === null" @click="older">较早记录</button>
    </div>

  </section>
</template>

<style scoped>
.applied-scope { overflow-wrap: anywhere; }
</style>
