<script setup lang="ts">
import { computed } from 'vue'
import { useRoute } from 'vue-router'
import { ArrowLeft, Files } from '@element-plus/icons-vue'
import Screens from '../../screens/pages/Screens.vue'

const props = defineProps<{ id?: string }>()
const route=useRoute()
const versionSource=computed(()=>typeof route.query.versionOf==='string'&&/^[a-f0-9]{32}$/.test(route.query.versionOf)?route.query.versionOf:undefined)
</script>

<template>
  <div class="page import-page">
    <header class="import-page-head">
      <div class="import-identity">
        <span class="import-mark"><Files aria-hidden="true"/></span>
        <div>
          <h1>导入任务</h1>
          <p>预览外部图纸、检查诊断和测点映射，再提交为草稿。已发布画面不会自动更改。</p>
        </div>
      </div>
      <router-link class="outline link-button import-back" to="/screens"><ArrowLeft aria-hidden="true"/>画面管理</router-link>
      <ol class="import-steps" aria-label="导入流程">
        <li><span aria-hidden="true">1</span>选择文件</li>
        <li><span aria-hidden="true">2</span>转换与诊断</li>
        <li><span aria-hidden="true">3</span>核对候选映射</li>
        <li><span aria-hidden="true">4</span>提交草稿</li>
      </ol>
    </header>
    <Screens section="import" :batch-id="props.id" :version-source="versionSource" />
  </div>
</template>

<style scoped>
.import-page{min-height:100%;display:grid;gap:16px;align-content:start}
.import-page-head{display:grid;grid-template-columns:minmax(0,1fr) auto;gap:13px 16px;align-items:start;padding:clamp(12px,2vw,22px);border:1px solid var(--c-line);border-radius:var(--radius-lg);background:var(--ui-hero,var(--c-panel));box-shadow:var(--shadow)}
.import-identity{display:flex;align-items:flex-start;gap:11px;min-width:0}
.import-mark{display:grid;place-items:center;flex:none;width:42px;height:42px;border-radius:var(--radius);background:var(--c-primary-soft);color:var(--c-primary)}
.import-mark svg{width:20px;height:20px}
.import-identity h1{margin:0;font:700 clamp(17px,2vw,22px)/1.25 var(--ui-heading,var(--font));color:var(--c-text)}
.import-identity p{margin:4px 0 0;color:var(--c-text-2);font-size:12px;line-height:1.55}
.import-back{display:inline-flex;align-items:center;gap:6px;white-space:nowrap}
.import-back svg{width:14px;height:14px}
.import-steps{grid-column:1/-1;display:flex;flex-wrap:wrap;gap:6px 9px;padding:10px 0 0;margin:0;border-top:1px solid var(--c-line);list-style:none}
.import-steps li{display:flex;align-items:center;gap:5px;min-height:22px;padding:0 8px 0 0;color:var(--c-text-2);font-size:11px;font-weight:600}
.import-steps span{display:grid;place-items:center;width:19px;height:19px;border-radius:var(--radius);background:var(--c-primary-soft);color:var(--c-primary);font-variant-numeric:tabular-nums}
@media(max-width:460px){
 .import-page-head{grid-template-columns:minmax(0,1fr)}
 .import-back{justify-self:start}
 .import-mark{width:34px;height:34px}
 .import-mark svg{width:17px;height:17px}
}
</style>
