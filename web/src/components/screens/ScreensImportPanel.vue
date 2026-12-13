<script setup lang="ts">
// Import workspace: file selection, conversion preview, staged batches, candidate
// mapping, per-screen results and version re-import. State and requests live in
// useScreensStage; this component renders the existing import copy and controls.
import { computed, inject, onMounted } from 'vue'
import { formatInZone } from '../../shared/time/time'
import { configuredTimeZone } from '../../shared/time/timeZone'
import { folderLabel as folderLabelOf } from '../../features/screens/screensList'
import { screensContextKey } from '../../features/screens/screensContext'
import type { StageScreen } from '../../features/screens/types'
import ImportCandidates from '../../features/screens/editor/bindings/ImportCandidates.vue'
import {drawingImportAccept,drawingImportModes} from '../../features/screens/drawingImportOptions'
import ScenePreview from '../../shared/scene/renderer/ScenePreview.vue'
import StageScenePreview from '../../features/imports/components/StageScenePreview.vue'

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
// A persisted partial result is reconciled with GET /imports/:id after a reload so
// the failure list/retry entry never depends on the transient stage object.
onMounted(() => { if (flow.commitRecord) void flow.refreshCommitState() })
</script>
<template>
 <section class="panel"><h2>导入预览</h2>
  <p v-if="flow.mgpNote.dockerNote" class="alert warning">{{flow.mgpNote.dockerNote}}</p>
  <details>
   <summary>导入格式与转换状态</summary>
   <p class="sub">{{flow.mgpNote.summary}}</p>
   <p class="sub">{{flow.mgpNote.capabilityLine}}</p>
   <p class="sub">{{flow.mgpNote.fontLine}}</p>
  </details>
  <div class="inline-form"><label>选择文件<input type="file" multiple :accept="drawingImportAccept" :disabled="busy||flow.stageWriteBusy" @change="flow.pick"></label><label>导入模式<select v-model="flow.importMode" :disabled="busy||flow.stageWriteBusy"><option v-for="item in drawingImportModes" :key="item.id" :value="item.id">{{item.label}}</option></select></label><label>画布宽度（可选）<input v-model="flow.width" type="number" min="1" :disabled="busy||flow.stageWriteBusy"></label><label>画布高度（可选）<input v-model="flow.height" type="number" min="1" :disabled="busy||flow.stageWriteBusy"></label>
    <button type="button" class="primary" :disabled="busy||flow.stageWriteBusy||!flow.importFile" @click="flow.stageImport">{{hasMgpFile?'转换并预览':'准备导入'}}</button>
    <button v-if="previewOnlyAvailable" type="button" class="outline" :disabled="busy||flow.stageWriteBusy" @click="flow.inspect">解析预览</button>
  </div>
  <p v-if="hasMgpFile" class="sub">先转换并暂存，不会自动创建草稿或发布。源动态和交互不会自动运行，候选点须人工核对。<template v-if="flow.importMode==='appearance'">外观模式显示静态预览。</template><template v-else-if="flow.importMode==='hybrid'">混合模式尚未可靠分离图元与预览，可能遮挡或重复绘制。</template></p>
  <div class="inline-form"><label>回导版本 ZIP（单画面版本导出包）<input type="file" accept=".zip" :disabled="busy||flow.stageWriteBusy||flow.versionStageBusy" @change="flow.pickVersion"></label><button class="outline" :disabled="busy||flow.stageWriteBusy||flow.versionStageBusy||!flow.versionFile" @click="flow.importVersionZip">暂存回导版本</button></div>
  <div v-if="pending.length"><p class="sub">暂存批次</p><button v-for="batch in pending" :key="batch.id" class="text-button" :disabled="busy||flow.stageWriteBusy" @click="flow.restoreStage(batch.id)">{{batch.kind}} · {{formatInZone(batch.createdMs, configuredTimeZone)}} · {{batch.id.slice(0,8)}}</button></div>
  <div v-if="flow.multiStageResults.length" class="table-wrap"><table><thead><tr><th>文件</th><th>结果</th><th>操作</th></tr></thead><tbody><tr v-for="item in flow.multiStageResults" :key="item.file"><td>{{item.file}}</td><td>{{item.error?('失败：'+item.error):('已暂存 · '+(item.screens||0)+' 个画面')}}</td><td><button v-if="item.id" type="button" class="text-button" :disabled="busy||flow.stageWriteBusy" @click="item.id && flow.restoreStage(item.id)">打开批次</button></td></tr></tbody></table></div>

  <div v-if="flow.stage">
   <h3>暂存预览</h3>
   <p class="sub">批次 {{flow.stage.id.slice(0,8)}} · 版本 {{flow.stage.version}} · 已保存的候选映射可随批次恢复，当前勾选和预览位置不会保存。<router-link :to="'/imports/'+flow.stage.id">打开批次详情</router-link></p>
   <p class="sub">{{flow.stage.screens.length}} 个画面 · {{flow.stage.screens.reduce((total,screen)=>total+screen.diagnostics.length,0)}} 条画面诊断 · 提交仅生成草稿，不会发布。</p>
   <p v-if="flow.stage.status==='partial'" class="alert warning">转换结果为部分结果：候选点 {{flow.stage.candidateCount||0}} 个待人工确认（问题 {{flow.stage.candidateIssueCount||0}} 条），动态绑定不会自动恢复；请在候选面板逐项确认后再提交或使用。<template v-if="flow.stage.converterVersion"> 转换版本 {{flow.stage.converterVersion}}。</template><template v-if="flow.stage.engine"> 引擎 {{flow.stage.engine}}<template v-if="flow.stage.isolation"> / {{flow.stage.isolation}}</template>。</template></p>
   <p v-else-if="flow.stage.status==='ok'" class="alert success">转换与暂存未报告部分结果；仍需人工检查预览、占位与绑定。</p>
   <div class="inline-form"><label>目标目录<select v-model="flow.importFolderId"><option value="">根目录</option><option v-for="f in folders" :key="f.id" :value="f.id">{{folderLabel(f.parentId)}}/{{f.name}}</option></select></label></div>
   <div class="inline-form"><a class="outline link-button" :href="'/api/v1/imports/'+flow.stage.id+'/original'">下载原始导入文件</a><a class="outline link-button" :href="'/api/v1/imports/'+flow.stage.id+'/report'">下载导入报告 JSON</a></div>
   <p v-if="flow.stageUncertain" class="alert warning">候选映射或版本状态需要核对，请从上方重新恢复暂存批次。</p>
   <div v-for="screen in flow.stage.screens" :key="flow.stage.id + screen.id">
    <div class="inline-form"><label><input v-model="screen.include" type="checkbox" :disabled="busy||flow.stageWriteBusy" style="display:inline;width:auto;min-height:0"> 选择</label><span>{{screen.sourcePath}} · {{screen.objectCount}} 对象 · {{screen.diagnostics.length}} 条诊断<template v-if="stageScreenStatus(screen)!=='staged'"> · 状态 {{commitScreenLabel(stageScreenStatus(screen))}}</template></span><label>名称<input v-model.trim="screen.name" :disabled="busy||flow.stageWriteBusy" required></label><label>访问标识<input v-model.trim="screen.slug" :disabled="busy||flow.stageWriteBusy" required pattern="[a-z0-9][a-z0-9-]*"></label><button type="button" class="text-button" :disabled="busy||flow.stageWriteBusy" @click="flow.cancelStageScreen(screen.id)">取消此画面</button><label>冲突策略（逐画面提交）<select v-model="screen.conflict" :disabled="busy||flow.stageWriteBusy"><option value="fail">失败（默认）</option><option value="skip">跳过</option><option value="rename">自动改名</option><option value="overwrite">覆盖同 slug 画面草稿</option></select></label></div>
    <ImportCandidates :key="flow.stage.id + screen.id + flow.stageEpoch" :batch-id="flow.stage.id" :screen-id="screen.id" :version="flow.stage.version" :selected-candidate-ids="flow.stageCandidateIds[screen.id]||[]" :candidate-total="candidateTotalOf(screen.id)" :disabled="busy||flow.stageWriteBusy||flow.stageUncertain" @busy-change="flow.onStageMappingBusy" @version-change="flow.onStageMappingVersion" @uncertain="flow.onStageMappingUncertain" @highlight="flow.onCandidateHighlight(screen.id,$event)" @candidates-page="flow.onStageCandidatePage(screen.id,$event)" @selection-change="flow.onStageCandidateSelection(screen.id,$event)"/>
    <details><summary>查看诊断</summary><pre class="diagnostics">{{JSON.stringify(screen.diagnostics,null,2)}}</pre></details>
    <StageScenePreview :key="flow.stage.id + screen.id" :batch-id="flow.stage.id" :screen-id="screen.id" :initial-scene="screen.scene" :highlight="flow.stageHighlights[screen.id]||null" :candidates="flow.stageCandidateScopes[screen.id]?.items||[]" :selected-candidate-ids="flow.stageCandidateIds[screen.id]||[]" @select-candidates="flow.onMarqueeSelect(screen.id,$event)"/>
    <p class="sub">候选标注范围：{{candidateScopeText(screen.id)}}<template v-if="flow.stageCandidateTotal!==null"> · 本批次共 {{flow.stageCandidateTotal}} 个候选（按页加载，不一次性全部拉取）</template></p>
   </div>
   <p v-if="hasCustomConflictPolicy" class="sub">已选自定义冲突策略，请使用逐画面提交。</p>
   <div class="quick"><button class="primary" :disabled="busy||flow.stageWriteBusy||flow.stageUncertain||hasCustomConflictPolicy" @click="flow.commitImport">确认创建草稿（整批）</button><button class="outline" :disabled="busy||flow.stageWriteBusy||flow.stageUncertain" @click="flow.commitPerScreen">逐画面提交（允许部分成功）</button><button class="outline" :disabled="busy||flow.stageWriteBusy||flow.stageUncertain" @click="flow.cancelImport">取消暂存</button></div>
  </div>

  <div v-if="flow.commitRecord" class="commit-result" data-import-commit-result>
   <h3>最近一次逐画面提交结果</h3>
   <p class="sub">批次 {{flow.commitRecord.batchId.slice(0,8)}} · 版本 {{flow.commitRecord.version}} · {{commitServerLabel}} · 成功 {{flow.commitCounts.committed}} 个 · 失败 {{flow.commitCounts.failed}} 个 · 跳过 {{flow.commitCounts.skipped}} 个<template v-if="flow.commitCounts.retried"> · 已重试 {{flow.commitCounts.retried}} 个</template></p>
   <p v-if="flow.perScreenNotice" class="sub">{{flow.perScreenNotice}}</p>
   <p v-if="flow.commitRecord.lastError" class="alert error" role="alert">提交中断：{{flow.commitRecord.lastError}}</p>
   <p v-if="flow.commitRecord.stale" class="alert warning">本地记录可能落后于服务端，请点击“刷新服务端状态”核对，成功画面不会被重复创建。</p>
   <p v-if="flow.commitStateError" class="alert error" role="alert">{{flow.commitStateError}}</p>
   <p v-if="flow.retryableCount" class="alert warning">失败画面可按行重试：重试只为失败画面生成新的暂存批次，已成功画面不会重复创建。</p>
   <div class="quick"><button type="button" class="outline" :disabled="busy||flow.commitStateBusy" @click="flow.refreshCommitState">{{flow.commitStateBusy?'刷新中…':'刷新服务端状态'}}</button><button v-if="flow.commitRecord.serverStatus==='staged'&&flow.resumableCount" type="button" class="outline" :disabled="busy||flow.stageWriteBusy||flow.stageUncertain" @click="flow.resumeCommit">继续提交剩余 {{flow.resumableCount}} 个画面</button><button v-if="flow.commitRecord.serverStatus==='staged'" type="button" class="outline" :disabled="busy||flow.stageWriteBusy" @click="flow.restoreStage(flow.commitRecord.batchId)">恢复该批次检查</button><button type="button" class="text-button" :disabled="busy" @click="flow.dismissCommitRecord">隐藏结果</button></div>
   <div class="table-wrap"><table><thead><tr><th>画面</th><th>来源</th><th>结果</th><th>说明</th></tr></thead><tbody><tr v-for="item in flow.commitRecord.screens" :key="item.id"><td>{{item.name||item.id.slice(0,8)}}</td><td>{{item.sourcePath||'—'}}</td><td>{{commitScreenLabel(item.status)}}</td><td>{{item.message||'—'}}<template v-if="item.status==='committed'&&item.screenId"> · 草稿 {{item.screenId.slice(0,8)}}</template><button v-if="commitRetryable(item.status)" type="button" class="text-button" :disabled="busy||flow.stageWriteBusy" @click="flow.retryFailedScreen(item)">重试</button></td></tr></tbody></table></div>
  </div>

  <div v-if="flow.importScreens.length"><label>画面<select v-model.number="flow.importIndex"><option v-for="(item,index) in flow.importScreens" :key="item.path" :value="index">{{item.path}}</option></select></label><ScenePreview :scene="flow.importScreens[flow.importIndex]?.result.scene"/><p class="sub">{{flow.importScreens[flow.importIndex]?.result.objectCount}} 个对象，{{flow.importScreens[flow.importIndex]?.result.diagnostics.length}} 项画面诊断。</p><details><summary>画面诊断</summary><pre class="diagnostics">{{JSON.stringify(flow.importScreens[flow.importIndex]?.result.diagnostics,null,2)}}</pre></details><details v-if="flow.importDiagnostics!=='[]'"><summary>文件诊断</summary><pre class="diagnostics">{{flow.importDiagnostics}}</pre></details></div>
 </section>
</template>

<style scoped>.diagnostics{max-height:240px;overflow:auto;white-space:pre-wrap;font:12px monospace;color:#526779}summary{cursor:pointer;margin:12px 0}.commit-result{margin-top:18px;border-top:1px solid #d8e1e8;padding-top:12px}.commit-result h3{margin:0 0 8px;font-size:15px}</style>
