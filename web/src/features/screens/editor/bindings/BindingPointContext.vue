<script setup lang="ts">
import { ref, watch } from 'vue'
import QualityBadge from '../../../../components/ui/QualityBadge.vue'
import { request, type Point, type Sample } from '../../../../shared/api/client'
import { formatInZone } from '../../../../shared/time/time'
import { configuredTimeZone } from '../../../../shared/time/timeZone'
import { boundedBindingRequest } from './manualBindingRequests'

const props = defineProps<{ point: Point; connection: string }>()
const revision = ref(0)
const state = ref<'loading' | 'failed' | 'ready'>('loading')
const quality = ref('unknown')
const checkedAt = ref(0)

watch([() => props.point, revision], async ([point], _, cleanup) => {
  const controller = new AbortController()
  let retired = false
  cleanup(() => { retired = true; controller.abort() })
  state.value = 'loading'
  try {
    const result = await boundedBindingRequest(signal =>
      request<{ items: (Sample & { connectionState?: string })[] }>(
        '/values/latest', 'POST', { pointIds: [point.id] }, signal,
      ), controller, 5000)
    if (retired) return
    const sample = result.items.find(item => item.pointId === point.id)
    const offline = !point.enabled || (sample?.connectionState && sample.connectionState !== 'connected')
    if (!sample || (sample.value == null && sample.quality === 'good')) quality.value = 'unknown'
    else if (offline && sample.value != null) quality.value = 'stale'
    else quality.value = sample.quality
    checkedAt.value = Date.now()
    state.value = 'ready'
  } catch {
    if (!retired) state.value = 'failed'
  }
}, { immediate: true })
</script>

<template>
  <section class="binding-context" aria-label="点位信息">
    <div>连接 {{ connection }} · 设备 {{ point.deviceLabel || '未设置' }} · 类型 {{ point.type }} · 单位 {{ point.unit || '未设置' }}</div>
    <div class="snapshot" role="status">
      <span v-if="state === 'loading'">正在读取质量…</span>
      <span v-else-if="state === 'failed'">质量读取失败</span>
      <template v-else>
        质量快照 <QualityBadge :quality="quality" />
        <time :datetime="new Date(checkedAt).toISOString()">{{ formatInZone(checkedAt, configuredTimeZone) }}</time>
      </template>
      <button type="button" class="text-button" :disabled="state === 'loading'" @click="revision++">刷新质量</button>
    </div>
  </section>
</template>

<style scoped>
.binding-context { padding: 8px 12px; background: var(--c-panel-2); font-size: 13px; overflow-wrap: anywhere; max-height: 25vh; overflow: auto; }
.snapshot { display: flex; flex-wrap: wrap; gap: 4px 8px; align-items: center; min-height: 32px; font-variant-numeric: tabular-nums; }
.binding-context .snapshot button { color: var(--c-primary); min-height: 32px; }
</style>
