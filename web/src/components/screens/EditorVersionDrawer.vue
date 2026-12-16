<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import AppModal from '../ui/AppModal.vue'
import ScreenVersions from '../../features/screens/components/ScreenVersions.vue'
import SceneVersionCompare from '../../features/screens/components/SceneVersionCompare.vue'
import type { RestoredVersion, Screen } from '../../features/screens/types'
import type { ScreenVersionItem } from '../../features/screens/screenVersionPage'

const props = defineProps<{ screen: Screen; busy: boolean; stale: boolean; unsaved: boolean }>()
const emit = defineEmits<{
  dismiss: []
  restored: [result: RestoredVersion]
  'restore-uncertain': [screenId: string]
  'busy-change': [busy: boolean]
}>()

const historical = ref<ScreenVersionItem | null>(null)
const historicalHeading = ref<HTMLElement | null>(null)
const drawerClose = ref<HTMLButtonElement | null>(null)
let comparisonOpener: HTMLElement | null = null
watch(() => props.screen.version, () => { historical.value = null })
async function inspect(item: ScreenVersionItem, event: MouseEvent) {
  comparisonOpener = event.currentTarget as HTMLElement
  historical.value = item
  await nextTick()
  historicalHeading.value?.focus()
}
async function closeComparison() {
  historical.value = null
  await nextTick()
  const opener = comparisonOpener
  comparisonOpener = null
  if (opener?.isConnected && opener.getClientRects().length && !opener.matches(':disabled')) opener.focus({preventScroll:true})
  else drawerClose.value?.focus({preventScroll:true})
}
function dismiss() {
  if (!props.busy) emit('dismiss')
}
</script>

<template>
  <AppModal class="version-drawer-mask" variant="drawer" label="版本记录" @dismiss="dismiss">
    <section class="version-drawer" :aria-busy="busy">
      <header class="drawer-head">
        <div><h2>版本记录</h2><p>{{screen.name}}</p></div>
        <button ref="drawerClose" type="button" class="drawer-close" aria-label="关闭版本记录" title="关闭版本记录" autofocus :disabled="busy" @click="dismiss">×</button>
      </header>
      <div class="drawer-body">
        <dl class="version-summary" aria-label="当前版本">
          <div>
            <dt>已保存草稿</dt>
            <dd v-if="screen.draftVersionId"><abbr :title="screen.draftVersionId">{{screen.draftVersionId.slice(0,8)}}</abbr></dd>
            <dd v-else>尚未保存</dd>
          </div>
          <div>
            <dt>线上版本</dt>
            <dd v-if="screen.publishedVersionId"><abbr :title="screen.publishedVersionId">{{screen.publishedVersionId.slice(0,8)}}</abbr></dd>
            <dd v-else>尚未发布</dd>
          </div>
        </dl>
        <p class="sub">发布记录可在 <router-link to="/settings/logs">操作日志</router-link> 核对。</p>
        <p v-if="unsaved" class="sub">画布有未保存修改</p>
        <p v-if="stale" role="alert" class="alert warning">版本状态需要核对。请重新打开画面后再恢复或比较。</p>
        <div v-else>
          <SceneVersionCompare v-if="!historical" :screen-id="screen.id" :expected-version="screen.version" :draft-id="screen.draftVersionId" :published-id="screen.publishedVersionId" :unsaved="unsaved" />
          <div v-else class="historical-compare">
            <div class="history-heading">
              <strong ref="historicalHeading" tabindex="-1">已选择修订 {{historical.revision}}</strong>
              <button type="button" class="text-button" @click="closeComparison">返回草稿对照</button>
            </div>
            <SceneVersionCompare :key="historical.id" :historical="historical" :screen-id="screen.id" :expected-version="screen.version" :draft-id="screen.draftVersionId" :published-id="screen.publishedVersionId" :unsaved="unsaved" />
          </div>
        </div>
        <ScreenVersions :screen-id="screen.id" :expected-version="screen.version" :can-restore="!busy&&!stale&&!unsaved" @restored="emit('restored',$event)" @restore-uncertain="emit('restore-uncertain',$event)" @busy-change="emit('busy-change',$event)">
          <template #version-action="{ item }">
            <button type="button" class="text-button" :aria-label="'对照修订 '+item.revision" :disabled="stale||busy||!screen.publishedVersionId" @click="inspect(item,$event)">对照线上</button>
          </template>
        </ScreenVersions>
        <footer class="drawer-footer">
          <router-link :to="'/screens/'+encodeURIComponent(screen.id)+'/versions'" target="_blank" rel="noopener">在新标签页打开版本与发布</router-link>
        </footer>
      </div>
    </section>
  </AppModal>
</template>

<style scoped>
.version-drawer-mask { padding: 0; justify-content: flex-end; align-items: stretch; }
.version-drawer { margin-left: auto; width: min(740px, 100%); height: 100%; display: flex; flex-direction: column; background: var(--c-panel); color: var(--c-text); box-shadow: var(--shadow); }
.drawer-head { flex: none; display: flex; gap: 12px; align-items: center; justify-content: space-between; padding: 12px 16px; border-bottom: 1px solid var(--c-line); }
.drawer-head h2, .drawer-head p { margin: 0; }
.drawer-head p, .version-summary p { font-size: 12px; color: var(--c-muted,var(--c-muted)); overflow-wrap: anywhere; }
.drawer-head button { flex: none; }
.drawer-body { flex: 1; min-height: 0; overflow: auto; padding: 0 16px 16px; }
.version-summary { display: grid; grid-template-columns: repeat(2, minmax(0,1fr)); gap: 8px; margin: 12px 0; }
.version-summary > div { border: 1px solid var(--c-line); border-radius: 4px; padding: 8px 10px; }
.version-summary dd { margin: 4px 0 0; font-weight: 600; font-variant-numeric: tabular-nums; }
.history-heading { display: flex; gap: 8px; align-items: center; justify-content: space-between; }
.drawer-footer { border-top: 1px solid var(--c-line); margin-top: 16px; padding-top: 12px; }
.drawer-close{border:0;background:transparent;color:var(--c-muted);font-size:22px;width:32px;height:32px;line-height:1;border-radius:6px}
.drawer-close:hover{background:var(--c-panel-2);color:var(--c-text)}
.drawer-head{padding:16px 20px}
.drawer-body{padding:4px 20px 20px}
.version-summary>div{padding:14px;background:var(--c-panel-2);border:0;border-radius:7px;color:var(--c-muted)}
.version-summary>div:last-child{background:var(--c-ok-soft)}
.version-summary dd{font:600 15px/1.5 ui-monospace,monospace;color:var(--c-text)}
.version-summary abbr{text-decoration:none}
.drawer-footer a{text-decoration:none}
</style>
