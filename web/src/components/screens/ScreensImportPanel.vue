<script setup lang="ts">
// Import workspace: file selection, conversion preview, staged batches, candidate
// mapping, per-screen results and version re-import. State and requests live in
// useScreensStage; presentation does not change the staging or commit contract.
import { computed, inject, nextTick, onMounted, ref, useId } from 'vue'
import { ArrowRight, Document, Download, Files, FolderOpened, Upload } from '@element-plus/icons-vue'
import { formatInZone } from '../../shared/time/time'
import { configuredTimeZone } from '../../shared/time/timeZone'
import { folderLabel as folderLabelOf } from '../../features/screens/screensList'
import { screensContextKey } from '../../features/screens/screensContext'
import type { StageScreen } from '../../features/screens/types'
import ImportCandidates from '../../features/screens/editor/bindings/ImportCandidates.vue'
import {drawingImportAccept,drawingImportModes} from '../../features/screens/drawingImportOptions'
import ScenePreview from '../../shared/scene/renderer/ScenePreview.vue'
import StageScenePreview from '../../features/imports/components/StageScenePreview.vue'

const props=defineProps<{batchId?:string;batchLoading?:boolean;batchError?:string;pendingLoading?:boolean;pendingError?:string;versionSource?:string}>()
const emit=defineEmits<{ 'open-batch':[id:string]; 'retry-batches':[] }>()
const host = inject(screensContextKey)!
const flow = host.flow
const busy = host.busy
const folders = host.folders
const pending = host.pending
const folderLabel = (id?: string) => folderLabelOf(host.folders.value, id)

const COMMIT_SCREEN_LABELS: Record<string, string> = { pending: '待提交', committed: '已创建草稿', failed: '失败', skipped: '已跳过', cancelled: '已取消', retried: '已重试' }
function commitScreenLabel(status: string) { return COMMIT_SCREEN_LABELS[status] || status }
const commitServerLabel = computed(() => {
  const record = flow.commitRecord
  if (!record) return ''
  if (record.status === 'in-progress') return '提交中'
  if (record.status === 'cancelled') return '已取消'
  if (record.serverStatus === 'committed') return '已提交'
  if (record.serverStatus === 'staged') return '批次暂存中（可继续提交）'
  return record.status === 'interrupted' ? '待核对' : '未知'
})
const commitRetryable = (status: string) => !!flow.commitRecord && flow.commitRecord.serverStatus === 'committed' && status === 'failed'
const stageScreenStatus = (screen: StageScreen): string => (screen as StageScreen & { status?: string }).status || 'staged'
const candidateScopeText = (screenId: string) => flow.stageCandidateScopes[screenId]?.text || '当前页候选未加载（打开下方“查看导入测点候选”后与本预览同步）'
const candidateTotalOf = (screenId: string): number | null => flow.stageCandidateTotals[screenId]?.total ?? null
const hasMgpFile = computed(() => flow.importFiles.some(file => file.name.toLowerCase().endsWith('.mgp')))
const previewOnlyAvailable = computed(() => flow.importFiles.length === 1 && !hasMgpFile.value)
const hasCustomConflictPolicy = computed(() => !!flow.stage?.screens.some(screen =>
  screen.include && screen.conflict && screen.conflict !== 'fail'))
const ids = useId()
const drawingInput = ref<HTMLInputElement>()
const versionInput = ref<HTMLInputElement>()
const versionHeading = ref<HTMLElement>()
const returnToVersion = computed(()=>/^[a-f0-9]{32}$/.test(props.versionSource??'')?'/screens/'+props.versionSource+'/versions':'')
const currentStage=computed(()=>!props.batchLoading&&!props.batchError&&(!props.batchId||flow.stage?.id===props.batchId)?flow.stage:null)
function openBatch(id:string){if(props.batchId)emit('open-batch',id);else void flow.restoreStage(id)}
async function retryScreen(item:Parameters<typeof flow.retryFailedScreen>[0]){
  await flow.retryFailedScreen(item)
  if(props.batchId&&flow.stage&&flow.stage.id!==props.batchId)emit('open-batch',flow.stage.id)
}
const fileCount = computed(() => flow.importFiles.length)
const selectedScreenCount = computed(() => flow.stage?.screens.filter(screen => screen.include).length ?? 0)
const stageDiagnosticCount = computed(() => flow.stage?.screens.reduce((count, screen) => count + screen.diagnostics.length, 0) ?? 0)
const importDisabled = computed(() => busy.value || flow.stageWriteBusy)
const commitRecordWriteDisabled = computed(() => importDisabled.value || !!(props.batchId && !currentStage.value))
const versionDisabled = computed(() => importDisabled.value || flow.versionStageBusy)
const batchKindLabel = (kind: string) => ({
  mgp: 'MGP', ht: 'HT / JSON', json: 'JSON', zip: 'ZIP', version: '版本 ZIP',
} as Record<string,string>)[kind.toLowerCase()] ?? kind

// A persisted partial result is reconciled with GET /imports/:id after a reload so
// the failure list/retry entry never depends on the transient stage object.
onMounted(() => {
  if (flow.commitRecord) void flow.refreshCommitState()
  if(!props.batchId&&returnToVersion.value)void nextTick(()=>versionHeading.value?.focus())
})
</script>
<template>
 <div class="import-workspace">
  <section v-if="!props.batchId" class="panel import-section" :aria-labelledby="ids+'-prepare'">
   <div class="import-section-head">
    <span class="import-icon"><Upload aria-hidden="true"/></span>
    <div><h2 :id="ids+'-prepare'">导入预览</h2><p>选择源文件开始转换，或打开版本导出包恢复草稿。</p></div>
   </div>
   <p v-if="flow.mgpNote.dockerNote" class="alert warning">{{flow.mgpNote.dockerNote}}</p>
   <div class="import-choices">
    <section class="import-choice" :aria-labelledby="ids+'-drawing'">
     <header class="import-card-head">
      <FolderOpened aria-hidden="true"/><div><h3 :id="ids+'-drawing'">文件与模式</h3><p>支持 MGP、HT / JSON 和 ZIP，可选择多个源文件。</p></div>
     </header>
     <div class="import-picker">
      <input ref="drawingInput" class="visually-hidden" tabindex="-1" aria-hidden="true" type="file" aria-label="选择文件" multiple :accept="drawingImportAccept" :disabled="importDisabled" @change="flow.pick">
      <button type="button" class="outline picker-button" :disabled="importDisabled" :aria-describedby="ids+'-source-selection'" @click="drawingInput?.click()"><FolderOpened aria-hidden="true"/>选择文件</button>
      <div :id="ids+'-source-selection'" class="picker-selection" role="status">
       <span v-if="!fileCount">尚未选择文件</span>
       <template v-else-if="fileCount===1"><strong>{{flow.importFiles[0].name}}</strong></template>
       <template v-else><strong>已选择 {{fileCount}} 个文件</strong><small>{{flow.importFiles.slice(0,3).map(file=>file.name).join('、')}}<template v-if="fileCount>3"> 等</template></small></template>
      </div>
     </div>
     <div class="import-fields">
      <label>导入模式<select v-model="flow.importMode" :disabled="importDisabled"><option v-for="item in drawingImportModes" :key="item.id" :value="item.id">{{item.label}}</option></select></label>
      <label>画布宽度（可选）<input v-model="flow.width" type="number" min="1" :disabled="importDisabled"></label>
      <label>画布高度（可选）<input v-model="flow.height" type="number" min="1" :disabled="importDisabled"></label>
     </div>
     <p v-if="hasMgpFile" class="import-note">先转换并暂存，不会自动创建草稿或发布。源动态和交互不会自动运行，候选点须人工核对。<template v-if="flow.importMode==='appearance'">外观模式显示静态预览。</template><template v-else-if="flow.importMode==='hybrid'">混合模式尚未可靠分离图元与预览，可能遮挡或重复绘制。</template></p>
     <div class="import-actions">
      <button type="button" class="primary" :disabled="importDisabled||!flow.importFile" @click="flow.stageImport">{{hasMgpFile?'转换并预览':'准备导入'}}</button>
      <button v-if="previewOnlyAvailable" type="button" class="outline" :disabled="importDisabled" @click="flow.inspect">解析预览</button>
     </div>
    </section>
    <section class="import-choice" :aria-labelledby="ids+'-version'">
     <header class="import-card-head">
      <Files aria-hidden="true"/><div><h3 ref="versionHeading" :id="ids+'-version'" tabindex="-1">回导版本 ZIP</h3><p>只接受从单个画面导出的版本 ZIP。回导仅暂存，不改变已发布画面。</p></div>
     </header>
     <div class="import-picker">
      <input ref="versionInput" class="visually-hidden" tabindex="-1" aria-hidden="true" type="file" aria-label="回导版本 ZIP（单画面版本导出包）" accept=".zip" :disabled="versionDisabled" @change="flow.pickVersion">
      <button type="button" class="outline picker-button" :disabled="versionDisabled" :aria-describedby="ids+'-zip-selection'" @click="versionInput?.click()"><FolderOpened aria-hidden="true"/>选择版本 ZIP</button>
      <div :id="ids+'-zip-selection'" class="picker-selection" role="status"><strong v-if="flow.versionFile">{{flow.versionFile.name}}</strong><span v-else>尚未选择版本包</span></div>
     </div>
     <div class="import-actions">
      <button type="button" class="outline" :disabled="versionDisabled||!flow.versionFile" @click="flow.importVersionZip">{{flow.versionStageBusy?'正在暂存…':'暂存回导版本'}}</button>
      <router-link v-if="returnToVersion" class="text-button" :to="returnToVersion">返回原画面版本与发布</router-link>
     </div>
    </section>
   </div>
   <details class="import-format">
    <summary>导入格式与转换状态</summary>
    <p>{{flow.mgpNote.summary}}</p><p>{{flow.mgpNote.capabilityLine}}</p><p>{{flow.mgpNote.fontLine}}</p>
   </details>
  </section>

  <section class="panel import-section" :aria-labelledby="ids+'-batches'">
   <div class="import-section-head">
    <span class="import-icon"><Files aria-hidden="true"/></span>
    <div><h2 :id="ids+'-batches'">暂存批次</h2><p>恢复转换结果、画面诊断和已保存的候选映射。</p></div>
   </div>
   <p v-if="props.pendingLoading" class="import-empty" role="status">正在读取暂存批次…</p>
   <p v-else-if="props.pendingError" class="alert error" role="alert">{{props.pendingError}} <button type="button" class="text-button" :disabled="importDisabled" @click="emit('retry-batches')">重试批次列表</button></p>
   <p v-else-if="!pending.length" class="import-empty">暂无可恢复的暂存批次。</p>
   <ul v-else class="import-batches">
    <li v-for="batch in pending" :key="batch.id">
     <button type="button" class="import-batch" :disabled="importDisabled" :aria-current="currentStage?.id===batch.id?'true':undefined" @click="openBatch(batch.id)">
      <span class="import-chip">{{batchKindLabel(batch.kind)}}</span>
      <span class="batch-time">{{formatInZone(batch.createdMs, configuredTimeZone)}}</span>
      <code>{{batch.id.slice(0,8)}}</code><span class="batch-open">{{currentStage?.id===batch.id?'当前批次':'恢复批次'}}</span><ArrowRight aria-hidden="true"/>
     </button>
    </li>
   </ul>
   <div v-if="!props.batchId&&flow.multiStageResults.length" class="table-wrap batch-results"><table><caption>本次多文件暂存结果</caption><thead><tr><th scope="col">文件</th><th scope="col">结果</th><th scope="col">操作</th></tr></thead><tbody><tr v-for="(item,index) in flow.multiStageResults" :key="index"><td>{{item.file}}</td><td>{{item.error?('失败：'+item.error):('已暂存 · '+(item.screens||0)+' 个画面')}}</td><td><button v-if="item.id" type="button" class="text-button" :disabled="importDisabled" @click="item.id && openBatch(item.id)">打开批次</button></td></tr></tbody></table></div>
  </section>

  <div v-if="props.batchId&&!currentStage" class="panel import-section">
   <p v-if="props.batchLoading" role="status">正在读取指定的暂存批次…</p>
   <p v-else-if="props.batchError" class="alert error" role="alert">{{props.batchError}} <button type="button" class="text-button" :disabled="importDisabled" @click="emit('open-batch',props.batchId)">重试读取批次</button></p>
   <p v-else class="sub">当前没有可操作的暂存预览。</p>
   <router-link to="/imports">返回导入任务</router-link>
  </div>
  <section v-if="currentStage" class="panel import-section import-stage" :aria-labelledby="ids+'-stage'">
   <div class="import-section-head stage-heading">
    <span class="import-icon"><Document aria-hidden="true"/></span>
    <div><h2 :id="ids+'-stage'">暂存预览</h2><p>批次 {{currentStage.id.slice(0,8)}} · 版本 {{currentStage.version}} · <router-link v-if="!props.batchId" :to="'/imports/'+currentStage.id">打开批次详情</router-link><router-link v-else to="/imports">返回导入任务</router-link></p></div>
    <div class="stage-metrics"><span class="import-chip">{{selectedScreenCount}} / {{currentStage.screens.length}} 个画面已选择</span><span class="import-chip">{{stageDiagnosticCount}} 条画面诊断</span></div>
   </div>
   <p class="import-note"><strong>提交仅生成草稿，不会发布。</strong> 已保存的候选映射可随批次恢复，当前勾选和预览位置不会保存。</p>
   <p v-if="currentStage.status==='partial'" class="alert warning">转换结果为部分结果：候选点 {{currentStage.candidateCount||0}} 个待人工确认（问题 {{currentStage.candidateIssueCount||0}} 条），动态绑定不会自动恢复；请在候选面板逐项确认后再提交或使用。<template v-if="currentStage.converterVersion"> 转换版本 {{currentStage.converterVersion}}。</template><template v-if="currentStage.engine"> 引擎 {{currentStage.engine}}<template v-if="currentStage.isolation"> / {{currentStage.isolation}}</template>。</template></p>
   <div class="stage-tools">
    <label>目标目录<select v-model="flow.importFolderId" :disabled="importDisabled"><option value="">根目录</option><option v-for="f in folders" :key="f.id" :value="f.id">{{folderLabel(f.parentId)}}/{{f.name}}</option></select></label>
    <div class="import-actions import-downloads">
     <a class="outline link-button" :href="'/api/v1/imports/'+currentStage.id+'/original'"><Download aria-hidden="true"/>下载原始导入文件</a>
     <a class="outline link-button" :href="'/api/v1/imports/'+currentStage.id+'/report'"><Download aria-hidden="true"/>下载导入报告 JSON</a>
    </div>
   </div>
   <p v-if="flow.stageUncertain" class="alert warning">候选映射或版本状态需要核对，请从上方重新恢复暂存批次。</p>
   <article v-for="screen in currentStage.screens" :key="currentStage.id + screen.id" class="import-drawing" :class="{'is-included':screen.include}">
    <div class="drawing-header">
     <label class="drawing-select"><input v-model="screen.include" type="checkbox" :aria-label="'选择画面 '+screen.sourcePath" :disabled="importDisabled">纳入提交</label>
     <div class="drawing-source"><h3>{{screen.sourcePath}}</h3><p>{{screen.objectCount}} 对象 · {{screen.diagnostics.length}} 条诊断</p></div>
     <div class="drawing-actions">
      <span class="import-chip drawing-status">{{stageScreenStatus(screen)==='staged'?'待提交':commitScreenLabel(stageScreenStatus(screen))}}</span>
      <button type="button" class="text-button danger-text" :disabled="importDisabled" @click="flow.cancelStageScreen(screen.id)">取消此画面</button>
     </div>
    </div>
    <div class="drawing-fields">
     <label>名称<input v-model.trim="screen.name" :disabled="importDisabled" required></label>
     <label>访问标识<input v-model.trim="screen.slug" :disabled="importDisabled" required pattern="[a-z0-9][a-z0-9-]*"></label>
     <label>冲突策略（逐画面提交）<select v-model="screen.conflict" aria-label="冲突策略（逐画面提交）" :disabled="importDisabled"><option value="fail">失败（默认）</option><option value="skip">跳过</option><option value="rename">自动改名</option><option value="overwrite">覆盖同 slug 画面草稿</option></select></label>
    </div>
    <ImportCandidates :key="currentStage.id + screen.id + flow.stageEpoch" :batch-id="currentStage.id" :screen-id="screen.id" :version="currentStage.version" :selected-candidate-ids="flow.stageCandidateIds[screen.id]||[]" :candidate-total="candidateTotalOf(screen.id)" :disabled="busy||flow.stageWriteBusy||flow.stageUncertain" @busy-change="flow.onStageMappingBusy" @version-change="flow.onStageMappingVersion" @uncertain="flow.onStageMappingUncertain" @highlight="flow.onCandidateHighlight(screen.id,$event)" @candidates-page="flow.onStageCandidatePage(screen.id,$event)" @selection-change="flow.onStageCandidateSelection(screen.id,$event)"/>
    <details class="import-details"><summary>查看诊断</summary><pre class="diagnostics">{{JSON.stringify(screen.diagnostics,null,2)}}</pre></details>
    <StageScenePreview :key="currentStage.id + screen.id" :batch-id="currentStage.id" :screen-id="screen.id" :initial-scene="screen.scene" :highlight="flow.stageHighlights[screen.id]||null" :candidates="flow.stageCandidateScopes[screen.id]?.items||[]" :selected-candidate-ids="flow.stageCandidateIds[screen.id]||[]" @select-candidates="flow.onMarqueeSelect(screen.id,$event)"/>
    <p class="sub">候选标注范围：{{candidateScopeText(screen.id)}}<template v-if="flow.stageCandidateTotal!==null"> · 本批次共 {{flow.stageCandidateTotal}} 个候选（按页加载，不一次性全部拉取）</template></p>
   </article>
   <p v-if="hasCustomConflictPolicy" class="sub">已选自定义冲突策略，请使用逐画面提交。</p>
   <div class="import-actions stage-submit"><button class="primary" :disabled="busy||flow.stageWriteBusy||flow.stageUncertain||hasCustomConflictPolicy" @click="flow.commitImport">确认创建草稿（整批）</button><button class="outline" :disabled="busy||flow.stageWriteBusy||flow.stageUncertain" @click="flow.commitPerScreen">逐画面提交（允许部分成功）</button><button class="outline" :disabled="busy||flow.stageWriteBusy||flow.stageUncertain" @click="flow.cancelImport">取消暂存</button></div>
  </section>

  <section v-if="flow.commitRecord&&(!props.batchId||flow.commitRecord.batchId===props.batchId)" class="panel import-section commit-result" data-import-commit-result>
   <h3>最近一次逐画面提交结果</h3>
   <p class="sub">批次 {{flow.commitRecord.batchId.slice(0,8)}} · 版本 {{flow.commitRecord.version}} · {{commitServerLabel}} · 成功 {{flow.commitCounts.committed}} 个 · 失败 {{flow.commitCounts.failed}} 个 · 跳过 {{flow.commitCounts.skipped}} 个<template v-if="flow.commitCounts.retried"> · 已重试 {{flow.commitCounts.retried}} 个</template></p>
   <p v-if="flow.perScreenNotice" class="sub">{{flow.perScreenNotice}}</p>
   <p v-if="flow.commitRecord.lastError" class="alert error" role="alert">提交中断：{{flow.commitRecord.lastError}}</p>
   <p v-if="flow.commitRecord.stale" class="alert warning">本地记录可能落后于服务端，请点击“刷新服务端状态”核对，成功画面不会被重复创建。</p>
   <p v-if="flow.commitStateError" class="alert error" role="alert">{{flow.commitStateError}}</p>
   <p v-if="flow.retryableCount" class="alert warning">失败画面可按行重试：重试只为失败画面生成新的暂存批次，已成功画面不会重复创建。</p>
   <div class="quick"><button type="button" class="outline" :disabled="busy||flow.commitStateBusy" @click="flow.refreshCommitState">{{flow.commitStateBusy?'刷新中…':'刷新服务端状态'}}</button><button v-if="flow.commitRecord.serverStatus==='staged'&&flow.resumableCount" type="button" class="outline" :disabled="commitRecordWriteDisabled||flow.stageUncertain" @click="flow.resumeCommit">继续提交剩余 {{flow.resumableCount}} 个画面</button><button v-if="flow.commitRecord.serverStatus==='staged'" type="button" class="outline" :disabled="busy||flow.stageWriteBusy" @click="openBatch(flow.commitRecord.batchId)">恢复该批次检查</button><button type="button" class="text-button" :disabled="busy" @click="flow.dismissCommitRecord">隐藏结果</button></div>
   <div class="table-wrap"><table><thead><tr><th>画面</th><th>来源</th><th>结果</th><th>说明</th></tr></thead><tbody><tr v-for="item in flow.commitRecord.screens" :key="item.id"><td>{{item.name||item.id.slice(0,8)}}</td><td>{{item.sourcePath||'—'}}</td><td>{{commitScreenLabel(item.status)}}</td><td>{{item.message||'—'}}<template v-if="item.status==='committed'&&item.screenId"> · 草稿 {{item.screenId.slice(0,8)}}</template><button v-if="commitRetryable(item.status)" type="button" class="text-button" :disabled="commitRecordWriteDisabled" @click="retryScreen(item)">重试</button></td></tr></tbody></table></div>
  </section>

  <section v-if="!props.batchId&&flow.importScreens.length" class="panel import-section"><label>画面<select v-model.number="flow.importIndex"><option v-for="(item,index) in flow.importScreens" :key="item.path" :value="index">{{item.path}}</option></select></label><ScenePreview :scene="flow.importScreens[flow.importIndex]?.result.scene"/><p class="sub">{{flow.importScreens[flow.importIndex]?.result.objectCount}} 个对象，{{flow.importScreens[flow.importIndex]?.result.diagnostics.length}} 项画面诊断。</p><details><summary>画面诊断</summary><pre class="diagnostics">{{JSON.stringify(flow.importScreens[flow.importIndex]?.result.diagnostics,null,2)}}</pre></details><details v-if="flow.importDiagnostics!=='[]'"><summary>文件诊断</summary><pre class="diagnostics">{{flow.importDiagnostics}}</pre></details></section>
 </div>
</template>

<style scoped>
.import-workspace,.import-section,.import-choice{display:grid;gap:14px;min-width:0}
.import-workspace{gap:16px}
.import-section{padding:clamp(12px,2vw,22px);border-radius:var(--radius-lg);box-shadow:var(--shadow)}
.import-section-head,.import-card-head{display:flex;align-items:flex-start;gap:11px;min-width:0}
.import-section-head h2,.import-card-head h3,.drawing-source h3,.commit-result h3{margin:0;font-family:var(--ui-heading,var(--font));color:var(--c-text);line-height:1.32}
.import-section-head h2{font-size:17px}
.import-card-head h3,.drawing-source h3,.commit-result h3{font-size:14px}
.import-section-head p,.import-card-head p,.drawing-source p{margin:4px 0 0;color:var(--c-muted);font-size:12px;line-height:1.55}
.import-icon{display:grid;place-items:center;flex:0 0 36px;height:36px;border-radius:var(--radius);color:var(--c-primary);background:var(--c-primary-soft)}
.import-icon svg{width:18px;height:18px}
.import-choices{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,21rem),1fr));gap:12px}
.import-choice{align-content:start;padding:14px;border:1px solid var(--c-line);border-radius:var(--radius-lg);background:var(--c-panel-2)}
.import-card-head>svg,.picker-button svg,.import-downloads svg,.import-batch svg{flex:none;width:16px;height:16px}
.import-card-head>svg{margin-top:2px;color:var(--c-primary)}
.import-picker{position:relative;display:flex;flex-wrap:wrap;align-items:center;gap:8px 10px;min-width:0;padding:9px 10px;background:var(--c-panel);border:1px solid var(--c-line);border-radius:var(--radius)}
.import-picker .visually-hidden{min-height:0}
.import-workspace :is(button,a,summary):focus-visible{outline:2px solid var(--c-primary);outline-offset:2px}
.picker-button,.import-downloads a{display:inline-flex;align-items:center;gap:7px}
.picker-selection{display:grid;flex:1 1 9rem;min-width:0;font-size:12px;color:var(--c-muted);overflow-wrap:anywhere}
.picker-selection strong{color:var(--c-text);font-weight:600}
.picker-selection small{font-size:11px;line-height:1.45}
.import-fields,.drawing-fields{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,8rem),1fr));gap:10px}
.import-fields label,.drawing-fields label,.stage-tools label{display:grid;gap:4px;min-width:0;font-size:12px;font-weight:600;color:var(--c-text-2)}
.import-fields :is(input,select),.drawing-fields :is(input,select),.stage-tools select{width:100%;min-width:0}
.import-actions{display:flex;flex-wrap:wrap;align-items:center;gap:8px;min-width:0}
.import-note,.import-empty{padding:9px 12px;margin:0;border:1px solid var(--c-line);border-radius:var(--radius);background:var(--c-panel-2);color:var(--c-text-2);font-size:12px;line-height:1.55}
.import-note strong{color:var(--c-text)}
.import-format,.import-details{padding:8px 11px;border:1px solid var(--c-line);border-radius:var(--radius);background:var(--c-panel)}
.import-format p{margin:5px 0;color:var(--c-muted);font-size:12px;line-height:1.5}
.import-format summary,.import-details summary{margin:0;color:var(--c-primary);font-weight:600;cursor:pointer}
.import-batches{display:grid;gap:6px;padding:0;margin:0;list-style:none}
.import-batch{display:flex;align-items:center;text-align:start;flex-wrap:wrap;gap:6px 10px;width:100%;padding:8px 10px;border:1px solid var(--c-line);border-radius:var(--radius);background:var(--c-panel);color:var(--c-text);font-size:12px;white-space:normal}
.import-batch[aria-current=true],.import-batch:hover:enabled{border-color:var(--c-primary);background:var(--c-primary-soft)}
.import-batch:disabled{cursor:not-allowed;opacity:.7}
.import-batch code,.batch-open{color:var(--c-muted)}
.batch-open{margin-inline-start:auto;color:var(--c-primary);font-weight:600}
.batch-results caption{text-align:start;padding:0 0 6px;font-weight:600;color:var(--c-text)}
.import-chip{max-width:100%;display:inline-block;padding:3px 7px;border:1px solid var(--c-line);border-radius:var(--radius);background:var(--c-panel-2);color:var(--c-text-2);font-size:11px;font-weight:600;line-height:1.25;overflow-wrap:anywhere}
.stage-heading,.drawing-header,.stage-tools{display:flex;flex-wrap:wrap;align-items:center;gap:9px 12px}
.stage-metrics{display:flex;flex-wrap:wrap;gap:6px;margin-inline-start:auto}
.stage-tools{justify-content:space-between;padding-block:0 3px}
.stage-tools label{flex:0 1 15rem}
.import-drawing{display:grid;gap:10px;min-width:0;padding:12px;background:var(--c-panel-2);border:1px solid var(--c-line);border-radius:var(--radius-lg)}
.import-drawing.is-included{border-inline-start:3px solid var(--c-primary)}
.drawing-select{display:flex;gap:7px;align-items:center;flex:none;min-height:36px;font-size:12px;font-weight:600;color:var(--c-text)}
.drawing-select input{width:16px;height:16px;min-height:0;accent-color:var(--c-primary)}
.drawing-source{flex:1 1 11rem;min-width:0;overflow-wrap:anywhere}
.drawing-source p{margin:2px 0 0}
.drawing-actions{display:flex;flex-wrap:wrap;align-items:center;gap:8px;margin-inline-start:auto}
.drawing-actions button{min-height:32px}
.stage-submit{padding-top:10px;border-top:1px solid var(--c-line)}
.diagnostics{max-height:240px;overflow:auto;white-space:pre-wrap;overflow-wrap:anywhere;font:12px monospace;color:var(--c-text-2)}
@media (max-width:560px){
 .stage-metrics,.drawing-actions{margin-inline-start:0}
 .stage-tools label{flex:1 0 100%}
 .import-section-head,.import-card-head{gap:8px}
 .import-choice{padding:10px}
 .import-batch code{overflow-wrap:anywhere}
}
@media (max-width:460px){
 .drawing-fields{grid-template-columns:minmax(0,1fr)}
}
</style>
