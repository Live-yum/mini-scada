// 发布/取消发布/发布快照预览（计划 §4.3 的 useScreenPublish）：发布仍与保存
// 分离，均带 expectedVersion CAS 与发布后快照校验。
import { request } from '../../shared/api/client'
import { publishSnapshotMatches, publishWarningConfirmText, unpublishSnapshotMatches } from './screensDraft'
import { fetchScreenRow, rememberScreen, type ScreensEditorContext } from './screensEditorContext'
import { readPublishCheck, type SavedDraftCheck } from './publishChecks'
import type { EditorDocuments } from './useEditorDocuments'
import type { Screen } from './types'

export interface ScreenPublishDeps {
  ctx: ScreensEditorContext
  docs?: Pick<EditorDocuments, 'syncActiveDocFromScreen'>
  hasUnsavedChanges: () => boolean
}

export function useScreenPublish({ ctx, docs, hasUnsavedChanges }: ScreenPublishDeps) {
  function sendPublish(id: string, expected: number, confirmWarnings: boolean, note: string) {
    return request(`/screens/${id}/publish`, 'POST', {expectedVersion:expected,...(confirmWarnings?{confirmWarnings:true}:{}),...(note?{note}:{})})
  }
  async function reconcile(
    id: string,
    matches: (row: Screen) => boolean,
    success: string,
    unreadable: string,
    conflict: string,
  ) {
    const isCurrent = () => ctx.selected.value?.id === id
    if (isCurrent()) {
      ctx.versionStale.value = true
      docs?.syncActiveDocFromScreen()
    }
    let current: Screen
    try { current = await fetchScreenRow(id) } catch {
      if (!isCurrent()) return
      throw Error(unreadable)
    }
    if (!isCurrent()) return
    if (!matches(current)) throw Error(conflict)
    rememberScreen(ctx, current)
    ctx.selected.value = current
    ctx.versionStale.value = false
    docs?.syncActiveDocFromScreen()
    ctx.notice.value = success
  }
  async function checkDraft(): Promise<SavedDraftCheck | null> {
    let checked: SavedDraftCheck | null = null
    await ctx.execute(async () => {
      const target = ctx.selected.value
      if (!target?.draftVersionId || ctx.versionStale.value) return
      if (hasUnsavedChanges()) throw Error('请先保存当前修改，再检查发布')
      const { id, name, version, draftVersionId } = target
      const data = await request<unknown>(`/screens/${encodeURIComponent(id)}/publish-check?expectedVersion=${version}`)
      const current = ctx.selected.value
      if (hasUnsavedChanges() || current?.id !== id || current.version !== version || current.draftVersionId !== draftVersionId) {
        throw Error('草稿在检查时已变化，请保存后重试')
      }
      checked = readPublishCheck(data, { screenId: id, name, screenVersion: version, draftVersionId })
    })
    return checked
  }
  async function publish(input?:unknown) {
    const note=typeof input==='string'?input.trim():''
    await ctx.execute(async () => {
      const target = ctx.selected.value
      if (!target || ctx.versionStale.value) return
      if (hasUnsavedChanges()) throw Error('请先保存当前修改，再发布草稿')
      const { id, version: expected, draftVersionId: draft } = target
      try {
        await sendPublish(id, expected, false,note)
      } catch (e) {
        const apiErr = e as { code?: string; details?: unknown }
        if (apiErr.code !== 'PUBLISH_WARNINGS') throw e
        if (ctx.selected.value?.id !== id || !confirm(publishWarningConfirmText(apiErr.details)) || ctx.selected.value?.id !== id) return
        await sendPublish(id, expected, true,note)
      }
      await reconcile(id, row => publishSnapshotMatches(row, expected, draft), '已发布保存的草稿',
        '草稿已发布，但读取最新版本失败；请重新选择画面并核对',
        '草稿已发布，但画面随后被修改；请重新选择并核对')
    })
  }
  async function unpublish() {
    await ctx.execute(async () => {
      const target = ctx.selected.value
      if (!target || ctx.versionStale.value || !confirm('确定取消发布此画面？')) return
      const { id, version: expected } = target
      await request(`/screens/${id}/unpublish`, 'POST', { expectedVersion: expected })
      await reconcile(id, row => unpublishSnapshotMatches(row, expected), '已取消发布',
        '画面已取消发布，但读取最新版本失败；请重新选择画面并核对',
        '画面已取消发布，但画面随后被修改；请重新选择并核对')
    })
  }
  async function showPublished() {
    await ctx.execute(async () => {
      const target = ctx.selected.value
      if (!target) return
      if (!target.publishedVersionId) {
        ctx.error.value = '当前画面尚未发布，没有可预览的发布快照'
        return
      }
      const response = await fetch(`/api/v1/runtime/${encodeURIComponent(target.slug)}/scene`, { cache: 'no-store' })
      const body = await response.json()
      if (!response.ok) throw Error(body.error?.message || '读取发布快照失败')
      if (response.headers.get('X-Scene-Version') !== target.publishedVersionId) throw Error('发布版本已变化，请重新打开画面')
      const preview: unknown = body.data
      if (ctx.selected.value?.id === target.id && ctx.selected.value.publishedVersionId === target.publishedVersionId) {
        ctx.publishedPreview.value = preview
      }
    })
  }
  return { publish, unpublish, showPublished, checkDraft }
}

export type ScreenPublish = ReturnType<typeof useScreenPublish>
