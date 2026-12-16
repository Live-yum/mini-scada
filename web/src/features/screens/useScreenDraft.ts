// The structured scene is authoritative. Raw text is only a buffer for advanced
// JSON editing; the API serializes the captured scene once at the save boundary.
import { computed, onScopeDispose, toRaw, watch } from 'vue'
import { request } from '../../shared/api/client'
import { encodeDraftInSlices, shouldEncodeDraftInSlices } from './screensDraftBody'
import { blankSceneText, sceneText, saveSnapshotMatches } from './screensDraft'
import { fetchScreenRow, rememberScreen, type ScreensEditorContext } from './screensEditorContext'
import type { EditorDocuments } from './useEditorDocuments'
import type { Screen } from './types'

export const DRAFT_AUTOSAVE_DELAY_MS = 4000

export interface ScreenDraftDeps {
  ctx: ScreensEditorContext
  docs?: Pick<EditorDocuments, 'syncActiveDocFromScreen'>
  autoSaveEnabled?: () => boolean
}

export function useScreenDraft({ ctx, docs, autoSaveEnabled }: ScreenDraftDeps) {
  const paused = new Set<string>()
  let timer: ReturnType<typeof setTimeout> | undefined
  const displayText = computed(() => ctx.text.value ?? (ctx.draftPreview.value ? sceneText(toRaw(ctx.draftPreview.value)) : blankSceneText()))

  function applyScreenScene(current: Screen, scene: unknown) {
    ctx.selected.value = current
    ctx.text.value = null
    ctx.savedScene.value = toRaw(scene)
    ctx.draftPreview.value = toRaw(scene)
    ctx.publishedPreview.value = null
    ctx.jsonDirty.value = false
    ctx.pendingInputs.clear()
    ctx.versionStale.value = false
    paused.delete(current.id)
  }
  function editorChange(scene: unknown, appliedInput: string) {
    if (toRaw(ctx.draftPreview.value) !== toRaw(scene) || ctx.jsonDirty.value) {
      ctx.draftPreview.value = toRaw(scene)
      if (!ctx.jsonDirty.value) ctx.text.value = null
      docs?.syncActiveDocFromScreen()
    }
    if (appliedInput) ctx.pendingInputs.delete(appliedInput)
  }
  async function renderDraft() {
    await ctx.execute(async () => {
      if (ctx.jsonDirty.value) {
        ctx.draftPreview.value = JSON.parse(ctx.text.value ?? '')
        ctx.jsonDirty.value = false
        docs?.syncActiveDocFromScreen()
      }
    })
  }
  function markEditorInput(event: Event) {
    const target = event.target
    const editorField = target instanceof HTMLInputElement
      || (typeof HTMLTextAreaElement !== 'undefined' && target instanceof HTMLTextAreaElement)
    if (!editorField || !target.dataset.editorKey) return
    // The browser may flush Vue updates between capture and the input handler.
    // A live field commits synchronously and needs protection only for invalid values.
    if (target.dataset.editorKey.endsWith(':fontSize') && Number(target.value) >= 1 && Number(target.value) <= 512) return
    ctx.pendingInputs.add(target.dataset.editorKey)
  }
  function cancelAutoSave() {
    if (timer !== undefined) clearTimeout(timer)
    timer = undefined
  }
  function canAutoSave() {
    const target = ctx.selected.value
    return !!autoSaveEnabled?.() && !!target && !paused.has(target.id)
      && ctx.draftDirty.value && !ctx.busy.value && !ctx.versionStale.value
      && !ctx.editorPending.value && !ctx.jsonDirty.value && !!ctx.draftPreview.value
  }
  async function performSave(automatic: boolean) {
    cancelAutoSave()
    await ctx.execute(async () => {
      const target = ctx.selected.value
      if (!target || ctx.versionStale.value) return
      if (ctx.editorPending.value) throw Error('图元属性输入尚未应用，请检查输入并使其失焦')
      if (automatic && (ctx.jsonDirty.value || !ctx.draftDirty.value)) return
      const { id, version: expected } = target
      const submittedText = ctx.text.value
      const wasJSONDirty = ctx.jsonDirty.value
      const scene = wasJSONDirty ? JSON.parse(submittedText ?? '') : toRaw(ctx.draftPreview.value)
      if (!scene || typeof scene !== 'object' || Array.isArray(scene)) throw Error('画面 JSON 必须是对象')
      const isCurrent = () => ctx.selected.value?.id === id
      let written = false
      try {
        const result = !wasJSONDirty&&shouldEncodeDraftInSlices(scene)
          ? await request<{versionId:string}>(`/screens/${id}/draft`,'PUT',await encodeDraftInSlices(expected,scene),undefined,'encoded-json')
          : await request<{ versionId: string }>(`/screens/${id}/draft`, 'PUT', { expectedVersion: expected, scene })
        written = true
        // Read back the originally written screen even if UI context changed.
        let current: Screen
        try { current = await fetchScreenRow(id) } catch {
          if (!isCurrent()) return
          throw Error('草稿写入后无法核对最新版本，请重新打开画面')
        }
        if (!isCurrent()) return
        if (!saveSnapshotMatches(current, expected, result.versionId)) throw Error('草稿写入后版本已变化，请重新打开画面核对')
        rememberScreen(ctx, current)
        ctx.selected.value = current
        ctx.savedScene.value = scene
        // Do not replace a visual scene just to acknowledge a save: that
        // would reset selection and history. Raw input is applied only if current.
        if (wasJSONDirty && ctx.text.value === submittedText) {
          ctx.draftPreview.value = scene
          ctx.jsonDirty.value = false
        }
        paused.delete(id)
        ctx.versionStale.value = false
        docs?.syncActiveDocFromScreen()
        ctx.notice.value = automatic ? '草稿已自动保存' : '草稿已保存'
      } catch (e) {
        if (!isCurrent()) return
        const status = (e as {status?: number} | null)?.status
        if (written || status === 409) ctx.versionStale.value = true
        paused.add(id)
        docs?.syncActiveDocFromScreen()
        if (status === 409) throw Error('草稿版本已变化，本地修改未覆盖服务器；请核对后重新打开')
        if (automatic) throw Error('自动保存已暂停：' + (e instanceof Error ? e.message : '请求失败'))
        throw e
      }
    })
  }
  function save() { return performSave(false) }
  if (autoSaveEnabled) {
    watch(
      [autoSaveEnabled, () => ctx.selected.value?.id, () => ctx.selected.value?.version,
        ctx.draftDirty, ctx.draftPreview, ctx.busy, ctx.versionStale, ctx.editorPending, ctx.jsonDirty],
      () => {
        cancelAutoSave()
        if (!canAutoSave()) return
        const id = ctx.selected.value?.id, version = ctx.selected.value?.version, scene = ctx.draftPreview.value
        timer = setTimeout(() => {
          timer = undefined
          if (canAutoSave() && ctx.selected.value?.id === id && ctx.selected.value?.version === version
            && ctx.draftPreview.value === scene) void performSave(true)
        }, DRAFT_AUTOSAVE_DELAY_MS)
      },
    )
    onScopeDispose(cancelAutoSave)
  }
  return { displayText, applyScreenScene, editorChange, renderDraft, markEditorInput, save }
}

export type ScreenDraft = ReturnType<typeof useScreenDraft>
