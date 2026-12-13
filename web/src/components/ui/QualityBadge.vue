<script setup lang="ts">
import { computed } from 'vue'
import { qualityStatus } from '../../shared/presentation/qualityStatus'
const props=defineProps<{quality?:unknown;simulated?:boolean}>()
const status=computed(()=>qualityStatus(props.quality))
</script>
<template><span class="quality-badge" :data-tone="status.tone" :data-quality="status.quality">{{status.label}}<template v-if="simulated">（仿真）</template></span></template>
