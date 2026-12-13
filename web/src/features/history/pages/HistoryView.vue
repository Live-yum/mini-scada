<script setup lang="ts">
import History from '../components/History.vue'
</script>

<template>
  <div class="page page-fixed iot-page history-page">
    <div class="page-head visually-hidden">
      <div>
        <h1>历史趋势</h1>
      </div>
    </div>
    <History />
  </div>
</template>

<style scoped>
.history-page { gap: 10px; }
</style>
