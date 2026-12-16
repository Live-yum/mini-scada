<script setup lang="ts">
import {computed,nextTick,onUnmounted,ref,watch} from 'vue'
import {ApiError,request,upload} from '../../../shared/api/client'

type Row={line:number;status:string;message?:string;column?:string;code:string;name:string}
type Issue={row:number;column?:string;level:string;code:string;message:string}
type Preview={id:string;version:number;rows:Row[];errors:number;conflicts:number;ready:boolean;issues?:Issue[];template?:string}

const emit=defineEmits<{committed:[]; committing:[pending:boolean]}>()
const file=ref<File|null>(null),modelFile=ref<File|null>(null),preview=ref<Preview|null>(null)
const error=ref(''),message=ref(''),previewing=ref(false),committing=ref(false)
type BatchOutcome='normal'|'unknown'|'committed'|'pending-apply'|'expired'
const outcome=ref<BatchOutcome>('normal')
const locked=computed(()=>committing.value||outcome.value==='unknown')
const checking=ref(false),checkNotice=ref('')
const resultTitle=ref<HTMLElement|null>(null), outcomeMessage=ref<HTMLElement|null>(null), inspectButton=ref<HTMLButtonElement|null>(null)
const errorBox=ref<HTMLElement|null>(null), progressMessage=ref<HTMLElement|null>(null)
const outcomeText=computed(()=>({
  normal:'',
  unknown:'未能确认原批次是否已提交。请先核对原批次，不要重复提交。',
  committed:'已核实此批次的配置已提交。未取得创建条数或采集器应用状态，请在测点管理中核对。',
  'pending-apply':'此批次的配置已提交，但采集器尚未应用。不要重复导入，请检查采集器运行状态。',
  expired:'此批次的预检已过期，不能再提交。若此前提交结果未知，请先在测点管理中核对后，再决定是否重新预检。',
}[outcome.value]))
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
const canCommit=computed(()=>outcome.value==='normal'&&!!preview.value?.ready && preview.value.rows.length>preview.value.conflicts)
let pending:AbortController|undefined
let pendingCheck:AbortController|undefined

function discard() {
  pendingCheck?.abort(); pendingCheck=undefined; checking.value=false
  outcome.value='normal'; checkNotice.value=''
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
function closePreview() {
  if (locked.value) return
  discard()
  void nextTick(()=>inspectButton.value?.focus?.())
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
onUnmounted(()=>{pending?.abort();pendingCheck?.abort()})

async function inspect() {
  if (!file.value||locked.value||previewing.value) return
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
      await nextTick()
      if (pending===ticket) resultTitle.value?.focus?.()
    }
  } catch(e) {
    if (pending===ticket) {
      error.value=e instanceof Error?e.message:'预览失败'
      await nextTick()
      if(pending===ticket)errorBox.value?.focus?.()
    }
  } finally {
    if (pending===ticket) {pending=undefined;previewing.value=false}
  }
}
async function checkOriginal() {
  const p=preview.value
  if (!p||outcome.value!=='unknown'||checking.value) return
  const ticket=new AbortController()
  pendingCheck=ticket
  checking.value=true;checkNotice.value=''
  try {
    const result=await request<{id:string;version:number;status:string}>('/point-imports/'+encodeURIComponent(p.id),'GET',undefined,ticket.signal)
    if(pendingCheck!==ticket) return
    if(result.id===p.id&&result.status==='committed'&&result.version>p.version) {
      outcome.value='committed'
      emit('committed')
      await nextTick()
      outcomeMessage.value?.focus?.()
    } else if(result.id===p.id&&result.status==='preview'&&result.version===p.version) {
      checkNotice.value='当前读到原批次仍为预检，不能证明先前请求已停止处理。此批次不会再次提交。'
    } else checkNotice.value='没有读到可确认的原批次状态。此批次不会再次提交。'
  } catch(e) {
    if(pendingCheck!==ticket) return
    if(e instanceof ApiError&&e.status===410&&e.code==='EXPIRED'){
      outcome.value='expired'
      await nextTick()
      outcomeMessage.value?.focus?.()
    } else checkNotice.value=e instanceof Error?e.message:'暂时无法核对原批次'
  } finally {
    if(pendingCheck===ticket){pendingCheck=undefined;checking.value=false}
  }
}
async function commit() {
  const p=preview.value
  if (!p||!canCommit.value||committing.value||!confirm('确认创建 '+(p.rows.length-p.conflicts)+' 个测点？'+p.conflicts+' 行冲突将跳过。')) return
  committing.value=true
  emit('committing',true)
  error.value=''
  void nextTick(()=>progressMessage.value?.focus?.())
  try {
    const result=await request<{created:number;skipped:number}>('/point-imports/'+encodeURIComponent(p.id)+'/commit','POST',{expectedVersion:p.version})
    if (!Number.isSafeInteger(result?.created)||!Number.isSafeInteger(result?.skipped)||result.created<0||result.skipped<0) throw Error('服务返回无效的提交结果')
    discard()
    message.value='已创建 '+result.created+' 条，跳过 '+result.skipped+' 条'
    emit('committed')
  } catch(e) {
    if(e instanceof ApiError&&e.code==='COLLECTOR_ERROR') outcome.value='pending-apply'
    else if(e instanceof ApiError&&e.status>=400&&e.status<500&&e.status!==408&&e.code!=='CONFLICT')
      error.value=e.message
    else outcome.value='unknown'
  } finally {
    committing.value=false
    emit('committing',false)
    await nextTick()
    const focusTarget=outcomeMessage.value??errorBox.value??resultTitle.value
    focusTarget?.focus?.()
  }
}
const states:Record<string,string>={ready:'待提交',conflict:'冲突，跳过',error:'错误'}
</script>

<template>
  <section class="panel point-file-panel">
    <h2>选择文件并预检</h2>
    <p class="sub">支持 UTF-8 CSV 和 XLSX，文件不超过 4 MiB。</p>
    <div v-if="error" ref="errorBox" class="alert error" role="alert" tabindex="-1">{{ error }}</div>
    <div v-if="message" ref="outcomeMessage" class="alert" role="status" tabindex="-1">{{ message }}</div>
    <div v-else-if="outcomeText" ref="outcomeMessage" :class="['alert', outcome === 'committed' ? '' : 'warning']" role="status" tabindex="-1">{{ outcomeText }}
      <button v-if="outcome==='unknown'" type="button" class="outline" :disabled="checking" @click="checkOriginal">{{ checking ? '正在核对…' : '核对原批次' }}</button>
    </div>
    <p v-if="checkNotice" class="sub" role="status">{{ checkNotice }}</p>
    <p v-if="committing" ref="progressMessage" class="sub" role="status" tabindex="-1">正在提交，请等待结果，勿离开本页。</p>
    <div class="inline-form upload-row">
      <label class="file-pick"><span class="visually-hidden">选择文件</span><span class="upload-picker"><input type="file" :disabled="locked" accept=".csv,.xlsx,text/csv,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet" @change="picked"><span aria-hidden="true">选择文件</span><span aria-hidden="true" :title="file?.name">{{ file?.name || '未选择文件' }}</span></span></label>
      <button ref="inspectButton" type="button" class="primary" :disabled="!file||previewing||locked" @click="inspect">{{ previewing ? '预检中…' : '预览' }}</button>
      <button v-if="preview||previewing" type="button" class="outline" :disabled="locked" @click="closePreview">关闭预览</button>
    </div>
    <label v-if="compatibleFile"><input type="checkbox" :checked="compatible" :disabled="locked" @change="changeMode"> 使用HT兼容模板</label>
    <div class="template-links">下载模板
      <a href="/api/v1/points/template.xlsx">XLSX 模板</a>
      <a href="/api/v1/points/template">CSV 模板</a>
    </div>
    <div v-if="compatible" class="inline-form">
      <label>模型测点表（可选）<span class="upload-picker"><input :key="modelInputKey" type="file" :disabled="locked" accept=".xlsx" @change="pickModel"><span aria-hidden="true">选择文件</span><span aria-hidden="true" :title="modelFile?.name">{{ modelFile?.name || '未选择文件' }}</span></span></label>
      <label>扫描周期单位<select v-model="scanUnit" :disabled="locked"><option value="">未选择</option><option value="s">秒</option><option value="ms">毫秒</option></select></label>
      <label>存储间隔单位<select v-model="historyUnit" :disabled="locked"><option value="">未选择</option><option value="s">秒</option><option value="ms">毫秒</option></select></label>
      <label>Modbus 寄存器基准<select v-model="registerBase" :disabled="locked"><option value="">未选择</option><option value="0">0 基（40001 → 1）</option><option value="1">1 基（40001 → 0）</option></select></label>
    </div>
    <template v-if="preview">
      <div class="inline-form">
        <h3 ref="resultTitle" tabindex="-1">预检结果</h3>
        <span class="sub">共 {{ preview.rows.length }} 行 · 错误 {{ preview.errors }} 行 · 冲突 {{ preview.conflicts }} 行</span>
        <button v-if="outcome==='normal'" type="button" class="primary" :disabled="!canCommit||committing" @click="commit">{{ committing?'正在提交…':'确认导入' }}</button>
        <span v-if="outcome==='normal' && !canCommit" class="sub">{{ preview.ready ? '没有可提交的新测点。' : '请修正预检错误后重新选择文件。' }}</span>
      </div>
      <template v-if="issues.length">
        <h4>模板诊断（{{ issues.length }} 条）</h4>
        <ul><li v-for="(issue,index) in issueRows" :key="(issuePage-1)*pageSize+index">[{{ issue.level }}] 第 {{ issue.row }} 行 {{ issue.column||'' }}：{{ issue.message }}</li></ul>
        <div class="pager" role="group" aria-label="模板诊断分页">
          <span role="status">第 {{ issuePage }} / {{ Math.ceil(issues.length/pageSize) }} 页 · 共 {{ issues.length }} 条</span>
          <button type="button" class="outline" :disabled="issuePage===1" @click="issuePage--">上一页诊断</button>
          <button type="button" class="outline" :disabled="issuePage*pageSize>=issues.length" @click="issuePage++">下一页诊断</button>
        </div>
      </template>
      <label>行状态 <select v-model="filter"><option value="all">全部</option><option v-for="(label,status) in states" :key="status" :value="status">{{ label }}</option></select></label>
      <div class="table-wrap" role="region" aria-label="预检明细滚动区" tabindex="0">
        <table aria-label="导入预检明细">
          <thead><tr><th>行</th><th>代码</th><th>名称</th><th>状态</th><th>列</th><th>说明</th></tr></thead>
          <tbody>
            <tr v-for="(row,index) in pageRows" :key="(page-1)*pageSize+index"><td>{{ row.line }}</td><td>{{ row.code }}</td><td>{{ row.name }}</td><td>{{ states[row.status]||row.status }}</td><td>{{ row.column||'—' }}</td><td>{{ row.message||'—' }}</td></tr>
            <tr v-if="!pageRows.length"><td colspan="6" class="empty">没有匹配的行</td></tr>
          </tbody>
        </table>
      </div>
      <div class="pager" role="group" aria-label="预检明细分页">
        <span role="status">第 {{ page }} / {{ pages }} 页 · 共 {{ filtered.length }} 行</span>
        <button type="button" class="outline" :disabled="page===1" @click="page--">上一页预检</button>
        <button type="button" class="outline" :disabled="page>=pages" @click="page++">下一页预检</button>
      </div>
    </template>
  </section>
</template>

<style scoped>
.point-file-panel, .point-file-panel .inline-form > *, .point-file-panel .table-wrap { min-inline-size: 0; }
.point-file-panel .inline-form, .point-file-panel .pager, .point-file-panel .alert { flex-wrap: wrap; }
.point-file-panel .alert button { margin-inline-start: 6px; }
.point-file-panel :is(.sub,li,td) { overflow-wrap:anywhere; }
.point-file-panel .table-wrap { max-inline-size:100%; }
.point-file-panel .upload-picker span:last-child { overflow:hidden; text-overflow:ellipsis; max-inline-size:min(52vw,280px); }
</style>
