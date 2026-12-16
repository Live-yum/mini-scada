<script setup lang="ts">
import { NAV_SECTIONS } from './navigation'
defineProps<{ id: string; path: string; activeSection: string }>()
const emit = defineEmits<{ choose: [] }>()
function choose(event: MouseEvent) {
  // A modifier click keeps the current drawer open when opening another tab.
  if (event.button === 0 && !event.ctrlKey && !event.metaKey && !event.altKey && !event.shiftKey) emit('choose')
}
</script>

<template>
  <nav :id="id" aria-label="工作台入口">
    <router-link v-for="section in NAV_SECTIONS" :key="section.key" :to="section.items[0].route"
      class="nav-primary-item" :class="{ active: activeSection === section.key }"
      :aria-current="activeSection === section.key ? (path === section.items[0].route ? 'page' : 'location') : undefined"
      :title="section.label" @click="choose">
      <svg class="nav-icon" viewBox="0 0 24 24" aria-hidden="true"><path :d="section.icon" /></svg>
      <span>{{ section.label }}</span>
    </router-link>
  </nav>
</template>
