<script setup lang="ts">
// 候选测点建议绑定（计划 §7）：展示与所选图元（按导入来源对象）相关的候选点位，
// 对唯一且类型兼容的匹配给出一键绑定；歧义或不兼容项提示改用下方样式绑定。
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { request, type Page, type Point } from '../../../../shared/api/client'
import { boundedBindingRequest } from './manualBindingRequests'
import { suggestBinding } from './bindingSuggestion'

type Candidate = { id: string; name: string; sourceObjectId?: string | number | null; x: number | null; y: number | null; source: string; confidence: string; status: string }
type Suggestion = { point: Point; property: 'text' | 'visible'; op: string; paramsJSON: string; label: string }
const props=defineProps<{screenId:string;selected:Record<string,any>|null;disabled:boolean}>()
const emit=defineEmits<{'configure-binding':[value:{point:Point;property:'text'|'visible';operator:string}]}>()

const items = ref<Candidate[]>([])
const suggestions = ref<Record<string, Suggestion | null>>({})
const reasons = ref<Record<string, string>>({})
const loading = ref(false)
const error = ref('')
let active = true
let pending: AbortController | undefined

const sourceId = computed(() => {
  const ref = props.selected?.sourceRef
  if (!ref || typeof ref !== 'object') return ''
  const value = (ref as { objectId?: unknown }).objectId
  return value === null || value === undefined ? '' : String(value)
})
const related = computed(() => (sourceId.value ? items.value.filter(item => String(item.sourceObjectId ?? '') === sourceId.value) : []))

watch(() => [props.screenId, sourceId.value] as const, () => { void load() }, { immediate: true })
onBeforeUnmount(() => { active = false; pending?.abort() })

async function load() {
  pending?.abort()
  const controller = new AbortController()
  pending = controller
  loading.value = true
  error.value = ''
  try {
    const data = await boundedBindingRequest(signal => request<{ items: Candidate[]; count: number }>(`/screens/${encodeURIComponent(props.screenId)}/binding-candidates`, 'GET', undefined, signal), controller, 10000)
    if (!active || controller.signal.aborted) return
    if (!data || !Array.isArray(data.items)) throw Error('候选测点响应无效')
    items.value = data.items
    await resolveSuggestions(controller.signal)
  } catch (e) {
    if (active && !controller.signal.aborted) error.value = e instanceof Error ? e.message : '读取候选测点失败'
  } finally {
    if (pending === controller) { pending = undefined; if (active) loading.value = false }
  }
}

// resolveSuggestions 建议绑定：候选名与测点 code/名称唯一精确匹配时给出方案。
async function resolveSuggestions(signal: AbortSignal) {
  const next: Record<string, Suggestion | null> = {}
  const why: Record<string, string> = {}
  for (const candidate of related.value) {
    if (candidate.status === 'confirmed') { next[candidate.id] = null; why[candidate.id] = '已确认绑定'; continue }
    try {
      const data = await request<Page<Point>>(`/points?pageSize=20&q=${encodeURIComponent(candidate.name)}`, 'GET', undefined, signal)
      const matches = (data?.items || []).filter(p => !p.archived && (p.code === candidate.name || p.name === candidate.name))
      if (!matches.length) { next[candidate.id] = null; why[candidate.id] = '没有精确匹配的测点，请在样式绑定中选择'; continue }
      if (matches.length > 1) { next[candidate.id] = null; why[candidate.id] = `匹配到 ${matches.length} 个测点，请人工选择`; continue }
      const point = matches[0]
      const suggestion = suggest(point, props.selected)
      next[candidate.id] = suggestion?.rule ? { point, ...suggestion.rule, label: suggestion.label } : null
      if (!suggestion?.rule) why[candidate.id] = suggestion?.reason || '类型不兼容，请样式绑定'
    } catch {
      next[candidate.id] = null
      why[candidate.id] = '测点查询失败，可重试或样式绑定'
    }
  }
  if (!active || signal.aborted) return
  suggestions.value = next
  reasons.value = why
}

const suggest = suggestBinding

function choose(candidate:Candidate){
 const suggestion=suggestions.value[candidate.id]
 if(props.disabled||!suggestion||!props.selected)return
 emit('configure-binding',{point:suggestion.point,property:suggestion.property,operator:suggestion.op})
}
</script>

<template>
  <section class="binding-candidates">
    <header class="candidates-head">
      <strong>候选测点建议</strong>
      <button type="button" class="text-button" :disabled="loading" @click="load">刷新</button>
    </header>
    <p v-if="!selected || !sourceId" class="sub">选择由导入生成的图元后，这里显示其原始候选点位与匹配建议。</p>
    <p v-else-if="loading" class="sub">正在读取候选测点…</p>
    <p v-else-if="!related.length" class="sub">该图元没有关联的候选测点（可能来自手工编辑或候选已被确认）。</p>
    <ul v-else class="candidate-list">
      <li v-for="candidate in related" :key="candidate.id" class="candidate-row">
        <div class="candidate-main">
          <strong class="mono">{{ candidate.name }}</strong>
          <span class="sub">原始候选点位 · {{ candidate.confidence }}</span>
          <template v-if="suggestions[candidate.id]">
            <span class="tag ok">建议：{{ suggestions[candidate.id]!.label }} → {{ suggestions[candidate.id]!.point.name }}（{{ suggestions[candidate.id]!.point.code }}）</span>
            <button type="button" class="primary" :disabled="disabled" @click="choose(candidate)">在样式中配置</button>
          </template>
          <span v-else class="tag warn" :title="reasons[candidate.id]">{{ reasons[candidate.id] || '无建议' }}</span>
        </div>
      </li>
    </ul>
    <p v-if="error" class="alert error" role="alert">{{ error }}</p>
  </section>
</template>

<style scoped>
.binding-candidates{display:flex;flex-direction:column;gap:6px;padding:8px;background:var(--c-panel-2);border:1px solid var(--c-line);border-radius:var(--radius)}
.candidates-head{display:flex;align-items:center;gap:8px;font-size:12.5px}
.candidate-list{list-style:none;margin:0;padding:0;display:flex;flex-direction:column;gap:6px}
.candidate-row{padding:6px 8px;background:var(--c-panel);border:1px solid var(--c-line);border-radius:var(--radius)}
.candidate-main{display:flex;flex-wrap:wrap;align-items:center;gap:6px;font-size:12px}
.mono{font-family:'Cascadia Mono',Consolas,monospace}
.tag{padding:2px 6px;border-radius:4px;font-size:11px;background:var(--c-panel-2);border:1px solid var(--c-line)}
.tag.ok{color:var(--c-ok);border-color:var(--c-ok)}
.tag.warn{color:var(--c-warn);border-color:var(--c-warn)}
button.primary{padding:3px 8px;font-size:12px}
</style>
