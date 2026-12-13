<script setup lang="ts">
import { computed } from 'vue'
import { catalogPreviewBox } from './industrialCatalog'
import type { EditorPresetPrimitive } from './editorPresets'

const props = defineProps<{ objects: EditorPresetPrimitive[] }>()
const box = computed(() => catalogPreviewBox(props.objects))
const coordinates = (item: EditorPresetPrimitive) => (item.points ?? []).map(p => `${p.x},${p.y}`).join(' ')
function paint(value: unknown, fallback = 'none') { return typeof value === 'string' ? value : fallback }
function measure(value: unknown, fallback = 0) { return typeof value === 'number' ? value : fallback }
</script>

<template>
  <svg class="catalog-drawing" :viewBox="box" aria-hidden="true" focusable="false">
    <g v-for="(item,index) in objects" :key="index" :transform="`translate(${item.x ?? 0} ${item.y ?? 0})`"
      :fill="paint(item.style?.fill)" :stroke="paint(item.style?.stroke)" :stroke-width="measure(item.style?.strokeWidth)">
      <rect v-if="item.type === 'rect'" :width="item.width" :height="item.height"/>
      <ellipse v-else-if="item.type === 'ellipse'" :cx="(item.width ?? 0)/2" :cy="(item.height ?? 0)/2" :rx="(item.width ?? 0)/2" :ry="(item.height ?? 0)/2"/>
      <text v-else-if="item.type === 'text'" x="0" :y="measure(item.style?.fontSize,14)" :font-size="measure(item.style?.fontSize,14)">{{item.text}}</text>
      <polygon v-else-if="item.closed" :points="coordinates(item)"/>
      <polyline v-else fill="none" :points="coordinates(item)"/>
    </g>
  </svg>
</template>
