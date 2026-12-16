<script setup lang="ts">
// 测点浏览面板（计划 §6.2 左栏「测点」）：搜索、连接筛选、分页列表、实时类型/
// 单位展示，选中图元后可一键按建议规则绑定（与数据绑定页签同一套校验）。
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { request, type Connection, type Page, type Point } from '../../shared/api/client'
import { boundedBindingRequest } from '../../features/screens/editor/bindings/manualBindingRequests'
import { suggestBinding } from '../../features/screens/editor/bindings/bindingSuggestion'

const props=defineProps<{screenId:string;selected:Record<string,any>|null;disabled:boolean}>()
const emit=defineEmits<{'configure-binding':[value:{point:Point;property:'visible'|'text';operator:string}]}>()

const query = ref('')
const appliedQuery = ref('')
const connectionFilter = ref('')
const page = ref(1)
const items = ref<Point[]>([])
const total = ref(0)
const connections = ref<Connection[]>([])
const loading = ref(false)
const error = ref('')
let active = true
let sequence = 0
let pending: AbortController | undefined

const pageLabel = computed(() => `第 ${page.value} 页 · 共 ${total.value} 个测点`)
const hasSelection = computed(() => !!props.selected && typeof props.selected.id === 'string')

watch(() => props.screenId, () => { void load(1, appliedQuery.value) }, { immediate: true })
onBeforeUnmount(() => { active = false; pending?.abort() })

async function load(next: number, queryText = appliedQuery.value) {
  const ticket = ++sequence
  pending?.abort()
  const controller = new AbortController()
  pending = controller
  loading.value = true
  error.value = ''
  try {
    const params = [`page=${next}`, 'pageSize=100', `q=${encodeURIComponent(queryText)}`]
    if (connectionFilter.value) params.push(`connectionId=${encodeURIComponent(connectionFilter.value)}`)
    const data = await boundedBindingRequest((signal: AbortSignal) => request<Page<Point>>(`/points?${params.join('&')}`, 'GET', undefined, signal), controller, 10000)
    if (!active || ticket !== sequence) return
    if (!data || !Array.isArray(data.items)) throw Error('测点列表响应无效')
    items.value = data.items.filter((p: Point) => !p.archived)
    total.value = data.total
    page.value = next
    appliedQuery.value = queryText
    if (!connections.value.length) {
      const conns = await request<Page<Connection>>(`/connections?pageSize=100`)
      if (active && Array.isArray(conns?.items)) connections.value = conns.items
    }
  } catch (e) {
    if (active && ticket === sequence) error.value = controller.signal.aborted ? '读取测点超时或已取消' : e instanceof Error ? e.message : '读取测点失败'
  } finally {
    if (pending === controller) { pending = undefined; if (active) loading.value = false }
  }
}

function search() {
  const value = query.value.trim()
  if (new TextEncoder().encode(value).length > 120) { error.value = '搜索条件不能超过 120 字节'; return }
  void load(1, value)
}

function connectionName(id: string) {
  return connections.value.find((c: Connection) => c.id === id)?.name ?? ''
}

function configureBinding(point:Point){
 if(props.disabled||!hasSelection.value)return
 const suggestion=suggestBinding(point,props.selected)
 if(!suggestion.rule){error.value=suggestion.reason||'请在样式中选择要绑定的属性';return}
 emit('configure-binding',{point,property:suggestion.rule.property,operator:suggestion.rule.op})
}
</script>

<template>
  <section class="points-browse">
    <form class="points-search" @submit.prevent="search">
      <input v-model="query" placeholder="搜索测点" aria-label="搜索测点">
      <select v-model="connectionFilter" aria-label="连接筛选" @change="search">
        <option value="">全部连接</option>
        <option v-for="c in connections" :key="c.id" :value="c.id">{{ c.name }}</option>
      </select>
      <button type="submit" class="outline" :disabled="loading">搜索</button>
    </form>
    <p class="sub">{{ pageLabel }}<template v-if="!hasSelection"> · 先在画布选择图元</template></p>
    <p v-if="error" class="alert error" role="alert">{{ error }}</p>
    <p v-if="loading" class="sub">读取中…</p>
    <ul v-else-if="items.length" class="point-list">
      <li v-for="point in items" :key="point.id">
        <div class="point-main">
          <strong class="mono">{{ point.code }}</strong>
          <span>{{ point.name }}</span>
          <span class="tag">{{ point.type }}</span>
          <span v-if="point.unit" class="tag">{{ point.unit }}</span>
          <span class="sub">{{ connectionName(point.connectionId) }}</span>
        </div>
        <button type="button" class="primary" :disabled="disabled || !hasSelection" :title="hasSelection ? '在样式中配置选中图元的绑定' : '先在画布选择图元'" @click="configureBinding(point)">配置绑定</button>
      </li>
    </ul>
    <p v-else class="sub">没有匹配的测点。</p>
    <div class="points-pager">
      <button type="button" class="outline" :disabled="loading || page <= 1" @click="load(page - 1, appliedQuery)">上一页</button>
      <button type="button" class="outline" :disabled="loading || page * 100 >= total" @click="load(page + 1, appliedQuery)">下一页</button>
    </div>
  </section>
</template>

<style scoped>
.points-browse{display:flex;flex-direction:column;gap:8px;padding:8px}
.points-search{display:flex;flex-direction:column;gap:6px}
.points-search input,.points-search select{width:100%}
.point-list{list-style:none;margin:0;padding:0;display:flex;flex-direction:column;gap:6px}
.point-list li{display:flex;align-items:center;gap:6px;padding:6px 8px;background:var(--c-panel-2);border:1px solid var(--c-line);border-radius:var(--radius)}
.point-main{display:flex;flex-wrap:wrap;align-items:center;gap:6px;flex:1;min-width:0;font-size:12px}
.mono{font-family:'Cascadia Mono',Consolas,monospace}
.tag{padding:2px 6px;border-radius:4px;font-size:11px;background:var(--c-panel);border:1px solid var(--c-line)}
button.primary{padding:3px 8px;font-size:12px}
.points-pager{display:flex;gap:6px}
.points-pager button{flex:1}
</style>
