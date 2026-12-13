import { ref } from 'vue'

// Shared with the application shell so logout cannot discard an open draft.
export const sceneDraftDirty = ref(false)
export function confirmDiscardScene(): boolean {
  return !sceneDraftDirty.value || confirm('当前画面有未保存的修改，离开将丢弃这些修改。确定继续？')
}
