<script setup lang="ts">
// HT Modbus TCP 通道模板导入：预览（解析+适配诊断）后按行确认创建连接。
// 预览无副作用；确认时服务端逐行校验，重名行跳过且绝不覆盖既有连接。
import { ref } from 'vue'
import { request, upload } from '../../shared/api/client'

type Row = { name: string; host: string; port: number; timeoutMs: number; enabled: boolean; group?: string; status: string; message?: string }
type Issue = { row: number; column?: string; level: string; code: string; message: string }
type Preview = { rows: Row[]; issues?: Issue[]; errors: number; ready: boolean }
type CommitResult = { created: number; skipped: number; results: Row[] }

const emit = defineEmits<{ committed: [] }>()
const file = ref<File | null>(null)
const preview = ref<Preview | null>(null)
const selected = ref<Record<string, boolean>>({})
const error = ref('')
const message = ref('')
const busy = ref(false)

function pick(e: Event) {
  file.value = (e.target as HTMLInputElement).files?.[0] || null
  preview.value = null
  error.value = ''
  message.value = ''
}
async function inspect() {
  if (!file.value) return
  busy.value = true
  error.value = ''
  message.value = ''
  try {
    const data = new FormData()
    data.append('file', file.value)
    preview.value = await upload<Preview>('/connection-imports/preview', data)
    const next: Record<string, boolean> = {}
    for (const row of preview.value.rows) if (row.status === 'ready') next[row.name] = true
    selected.value = next
  } catch (e) {
    error.value = e instanceof Error ? e.message : '预览失败'
  } finally {
    busy.value = false
  }
}
async function commit() {
  const p = preview.value
  if (!p || !p.ready) return
  const rows = p.rows.filter(row => row.status === 'ready' && selected.value[row.name])
  if (!rows.length) { error.value = '请至少勾选一条通道'; return }
  if (!confirm(`确认创建 ${rows.length} 条 Modbus TCP 连接？重名连接将跳过，不会覆盖现有配置。`)) return
  busy.value = true
  error.value = ''
  try {
    const result = await request<CommitResult>('/connection-imports/commit', 'POST', { rows })
    message.value = `已创建 ${result.created} 条，跳过 ${result.skipped} 条`
    preview.value = null
    file.value = null
    emit('committed')
  } catch (e) {
    error.value = e instanceof Error ? e.message : '提交失败'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <section class="panel">
    <h2>通道模板导入（Modbus TCP）</h2>
    <p class="sub">选择HT「Modbus TCP通道导入.xlsx」：主IP/主端口映射为 host/port，读超时(ms) 映射为 timeoutMs；禁用列映射为停用。冗余副站、帧间隔、系列等无等价字段会在预览中列明并忽略。</p>
    <div v-if="error" class="alert error" role="alert">{{ error }}</div>
    <div v-if="message" class="alert success">{{ message }}</div>
    <div class="inline-form">
      <label>选择文件<input type="file" accept=".xlsx" @change="pick"></label>
      <button class="outline" :disabled="!file || busy" @click="inspect">预览</button>
      <button v-if="preview" class="primary" :disabled="!preview.ready || busy" @click="commit">确认创建</button>
    </div>
    <template v-if="preview">
      <p class="sub">共 {{ preview.rows.length }} 行，错误 {{ preview.errors }} 行。</p>
      <div v-if="preview.issues?.length" class="alert warning">
        <strong>模板适配提示（共 {{ preview.issues.length }} 条）</strong>
        <ul style="margin:6px 0 0 18px;padding:0">
          <li v-for="issue in preview.issues.slice(0, 20)" :key="issue.row + issue.code + issue.message">[{{ issue.level }}] 第 {{ issue.row }} 行 {{ issue.column || '' }}：{{ issue.message }}</li>
        </ul>
      </div>
      <div class="table-wrap">
        <table>
          <thead><tr><th>选择</th><th>名称</th><th>主站</th><th>读超时(ms)</th><th>启用</th><th>状态</th><th>说明</th></tr></thead>
          <tbody>
            <tr v-for="row in preview.rows" :key="row.name">
              <td><input type="checkbox" v-model="selected[row.name]" :disabled="row.status !== 'ready'" style="display:inline;width:auto;min-height:0"></td>
              <td>{{ row.name }}</td>
              <td class="mono">{{ row.host }}:{{ row.port }}</td>
              <td>{{ row.timeoutMs }}</td>
              <td>{{ row.enabled ? '启用' : '停用' }}</td>
              <td>{{ row.status }}</td>
              <td>{{ row.message || '—' }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
  </section>
</template>
