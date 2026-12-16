<script setup lang="ts">
import {computed} from 'vue'
import { SCENE_OBJECT_LIMIT } from '../model/sceneLimits'
import SceneCanvas from './SceneCanvas.vue'
import type {AssetScope} from '../assets/imageAssets'
import {buildSceneModel} from '../model/sceneModel'
const props=defineProps<{scene:unknown;assetScope?:AssetScope;zoom?:number;compact?:boolean}>()
const model=computed(()=>buildSceneModel(props.scene,{},false))
</script>
<template>
 <div v-if="!model" class="scene-empty">画面格式无效，无法预览。</div>
 <div v-else>
  <p v-if="model.truncated" class="scene-warning">画面超过 {{SCENE_OBJECT_LIMIT}} 个对象，预览仅显示前 {{SCENE_OBJECT_LIMIT}} 个。</p>
  <p v-if="model.issues.length" class="scene-warning" role="status">⚠ 画面存在提示：{{model.issues.join('、')}}。请核对相关图元。</p>
  <SceneCanvas :model="model" :asset-scope="assetScope" :zoom="zoom" label="组态画面静态预览" />
  <p v-if="!compact" class="scene-note">仅静态预览；不执行脚本、动作或实时绑定。复杂路径及文字排版可能缺失。</p>
 </div>
</template>
<style scoped>.scene-empty,.scene-warning,.scene-note{padding:10px;color:var(--c-muted);font-size:12px}.scene-warning{color:var(--c-warn)}</style>
