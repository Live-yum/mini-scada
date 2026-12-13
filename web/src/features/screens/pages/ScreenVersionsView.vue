<script setup lang="ts">
import Screens from './Screens.vue'
const props = defineProps<{ id?: string }>()
</script>

<template>
  <Screens section="versions" :screen-id="props.id" />
</template>
