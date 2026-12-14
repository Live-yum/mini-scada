<script setup lang="ts">
import {computed,onUnmounted,ref,watch} from 'vue'
import {request,upload} from '../../../shared/api/client'

type Row={line:number;status:string;message?:string;column?:string;code:string;name:string}
type Issue={row:number;column?:string;level:string;code:string;message:string}
type Preview={id:string;version:number;rows:Row[];errors:number;conflicts:number;ready:boolean;issues?:Issue[];template?:string}

const emit=defineEmits<{committed:[]}>()
const file=ref<File|null>(null),modelFile=ref<File|null>(null),preview=ref<Preview|null>(null)
const error=ref(''),message=ref(''),previewing=ref(false),committing=ref(false)
const compatible=ref(false), modelInputKey=ref(0)
const scanUnit=ref(''),historyUnit=ref(''),registerBase=ref('')
const filter=ref('all'),page=ref(1),pageSize=50
const filtered=computed(()=>preview.value?.rows.filter(row=>filter.value==='all'||row.status===filter.value)??[])
const pages=computed(()=>Math.max(1,Math.ceil(filtered.value.length/pageSize)))
const pageRows=computed(()=>filtered.value.slice((page.value-1)*pageSize,page.value*pageSize))
const issuePage=ref(1)
const issues=computed(()=>preview.value?.issues??[])
const issueRows=computed(()=>issues.value.slice((issuePage.value-1)*pageSize,issuePage.value*pageSize))
const compatibleFile=computed(()=>file.value?.name.toLowerCase().endsWith('.xlsx')??false)
const canCommit=computed(()=>!!preview.value?.ready && preview.value.rows.length>preview.value.conflicts)
let pending:AbortController|undefined

function discard() {
  pending?.abort()
  pending=undefined
  previewing.value=false
  preview.value=null
  error.value=''
  message.value=''
  filter.value='all'
  page.value=1
  issuePage.value=1
}
function picked(e:Event) {
  const input=e.target as HTMLInputElement
  const next=input.files?.[0]??null
  discard()
  compatible.value=false
  modelFile.value=null
  modelInputKey.value++
  scanUnit.value=''
  historyUnit.value=''
  registerBase.value=''
  file.value=null
  if (!next) return
  if (!/\.(csv|xlsx)$/i.test(next.name) || next.size>4*1024*1024) {
    input.value=''
    error.value='请选择不超过 4 MiB 的 CSV 或 XLSX 文件'
    return
  }
  file.value=next
}
function pickModel(e:Event) {
  const input=e.target as HTMLInputElement
  const next=input.files?.[0]??null
  discard()
  modelFile.value=null
  if (next && (!/\.xlsx$/i.test(next.name)||next.size>4*1024*1024)) {
    input.value=''
    error.value='模型测点表须为不超过 4 MiB 的 XLSX 文件'
    return
  }
  modelFile.value=next
}
function changeMode(e:Event) {
  discard()
  compatible.value=(e.target as HTMLInputElement).checked
  if (!compatible.value) {
    modelFile.value=null
    modelInputKey.value++
    scanUnit.value=''
    historyUnit.value=''
    registerBase.value=''
  }
}
watch([scanUnit,historyUnit,registerBase],discard,{flush:'sync'})
watch(filter,()=>{page.value=1},{flush:'sync'})
onUnmounted(()=>pending?.abort())

async function inspect() {
  if (!file.value||committing.value||previewing.value) return
  discard()
  const ticket=new AbortController()
  pending=ticket
  previewing.value=true
  const data=new FormData()
  data.append('file',file.value)
  if (compatible.value) {
    if (modelFile.value) data.append('model',modelFile.value)
    if (scanUnit.value) data.append('scanUnit',scanUnit.value)
    if (historyUnit.value) data.append('historyUnit',historyUnit.value)
    if (registerBase.value) data.append('registerBase',registerBase.value)
  }
  try {
    const result=await upload<Preview>('/point-imports/preview',data,ticket.signal)
    if (pending===ticket) {
      preview.value=result
      if (result.template==='ht_channel_points') compatible.value=true
    }
  } catch(e) {
    if (pending===ticket) error.value=e instanceof Error?e.message:'预览失败'
  } finally {
    if (pending===ticket) {pending=undefined;previewing.value=false}
  }
}
async function commit() {
  const p=preview.value
  if (!p||!canCommit.value||committing.value||!confirm('确认创建 '+(p.rows.length-p.conflicts)+' 个测点？'+p.conflicts+' 行冲突将跳过。')) return
  committing.value=true
  error.value=''
  try {
    const result=await request<{created:number;skipped:number}>('/point-imports/'+encodeURIComponent(p.id)+'/commit','POST',{expectedVersion:p.version})
    discard()
    message.value='已创建 '+result.created+' 条，跳过 '+result.skipped+' 条'
    emit('committed')
  } catch(e) {error.value=e instanceof Error?e.message:'提交失败'}
  finally {committing.value=false}
}
const states:Record<string,string>={ready:'待提交',conflict:'冲突，跳过',error:'错误'}
</script>

<template>
  <section class="panel point-file-panel">
    <h2>选择文件并预检</h2>
    <p class="sub">支持 UTF-8 CSV 和 XLSX，文件不超过 4 MiB。</p>
    <div v-if="error" class="alert error" role="alert">{{ error }}</div>
    <div v-if="message" class="visually-hidden" role="status">{{ message }}</div>
    <div class="inline-form upload-row">
      <label class="file-pick"><span class="visually-hidden">选择文件</span><span class="upload-picker"><input type="file" :disabled="committing" accept=".csv,.xlsx,text/csv,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" @change="picked"><span aria-hidden="true">选择文件</span><span aria-hidden="true" :title="file?.name">{{ file?.name || '未选择文件' }}</span></span></label>
      <button type="button" class="primary" :disabled="!file||previewing||committing" @click="inspect">{{ previewing ? '预检中…' : '预览' }}</button>
      <button v-if="preview||previewing" type="button" class="outline" :disabled="committing" @click="discard">关闭预览</button>
    </div>
    <label v-if="compatibleFile"><input type="checkbox" :checked="compatible" :disabled="committing" @change="changeMode"> 使用HT兼容模板</label>
    <div class="template-links">下载模板
      <a href="/api/v1/points/template.xlsx">XLSX 模板</a>
      <a href="/api/v1/points/template">CSV 模板</a>
    </div>
    <div v-if="compatible" class="inline-form">
      <label>模型测点表（可选）<span class="upload-picker"><input :key="modelInputKey" type="file" :disabled="committing" accept=".xlsx" @change="pickModel"><span aria-hidden="true">选择文件</span><span aria-hidden="true" :title="modelFile?.name">{{ modelFile?.name || '未选择文件' }}</span></span></label>
      <label>扫描周期单位<select v-model="scanUnit" :disabled="committing"><option value="">未选择</option><option value="s">秒</option><option value="ms">毫秒</option></select></label>
      <label>存储间隔单位<select v-model="historyUnit" :disabled="committing"><option value="">未选择</option><option value="s">秒</option><option value="ms">毫秒</option></select></label>
      <label>Modbus 寄存器基准<select v-model="registerBase" :disabled="committing"><option value="">未选择</option><option value="0">0 基（40001 → 1）</option><option value="1">1 基（40001 → 0）</option></select></label>
    </div>
    <template v-if="preview">
      <div class="inline-form">
        <h3>预检结果</h3>
        <span class="sub">共 {{ preview.rows.length }} 行 · 错误 {{ preview.errors }} 行 · 冲突 {{ preview.conflicts }} 行</span>
        <button type="button" class="primary" :disabled="!canCommit||committing" @click="commit">确认导入</button>
      </div>
      <template v-if="issues.length">
        <h4>模板诊断（{{ issues.length }} 条）</h4>
        <ul><li v-for="(issue,index) in issueRows" :key="index">[{{ issue.level }}] 第 {{ issue.row }} 行 {{ issue.column||'' }}：{{ issue.message }}</li></ul>
        <div class="pager">
          <button type="button" class="outline" :disabled="issuePage===1" @click="issuePage--">上一页诊断</button>
          <button type="button" class="outline" :disabled="issuePage*pageSize>=issues.length" @click="issuePage++">下一页诊断</button>
        </div>
      </template>
      <label>行状态 <select v-model="filter"><option value="all">全部</option><option v-for="(label,status) in states" :key="status" :value="status">{{ label }}</option></select></label>
      <div class="table-wrap">
        <table aria-label="导入预检明细">
          <thead><tr><th>行</th><th>代码</th><th>名称</th><th>状态</th><th>列</th><th>说明</th></tr></thead>
          <tbody>
            <tr v-for="(row,index) in pageRows" :key="index"><td>{{ row.line }}</td><td>{{ row.code }}</td><td>{{ row.name }}</td><td>{{ states[row.status]||row.status }}</td><td>{{ row.column||'—' }}</td><td>{{ row.message||'—' }}</td></tr>
            <tr v-if="!pageRows.length"><td colspan="6" class="empty">没有匹配的行</td></tr>
          </tbody>
        </table>
      </div>
      <div class="pager">
        <span>第 {{ page }} / {{ pages }} 页</span>
        <button type="button" class="outline" :disabled="page===1" @click="page--">上一页预检</button>
        <button type="button" class="outline" :disabled="page>=pages" @click="page++">下一页预检</button>
      </div>
    </template>
  </section>
</template>
