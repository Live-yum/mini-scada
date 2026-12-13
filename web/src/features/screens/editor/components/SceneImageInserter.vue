<script setup lang="ts">
import {ref} from 'vue'
import ScreenImageUpload from '../../components/ScreenImageUpload.vue'
import {insertImageObject} from '../sceneImageInsert'
type ImageMeta={hash:string;mime:string;size:number;width:number;height:number}
const props=defineProps<{scene:unknown;screenId:string;disabled:boolean}>()
const emit=defineEmits<{change:[scene:unknown]}>()
const error=ref(''), notice=ref('')
function inserted(meta:ImageMeta){
 error.value='';notice.value=''
 const result=insertImageObject(props.scene,meta)
 if(!result){error.value='无法插入图片：场景或图片信息无效';return}
 emit('change',result.scene)
 notice.value=`已插入图片图元 ${result.objectId}；保存草稿后生效，可在属性面板调整位置和尺寸。`
}
</script>
<template>
 <section>
  <h3>插入图片</h3>
  <p class="sub">上传 PNG/JPEG 后插入草稿默认图层；保存草稿时服务端会校验资源并登记版本引用。更改只在当前草稿中生效。</p>
  <ScreenImageUpload :key="screenId" :screen-id="screenId" :disabled="disabled" @uploaded="inserted"/>
  <p v-if="error" class="alert error" role="alert">{{error}}</p>
  <p v-if="notice" class="sub" role="status">{{notice}}</p>
 </section>
</template>
