// 编辑器草稿/发布/恢复相关的纯辅助函数。把 JSON 结构与一致性判断集中在这里，
// 页面逻辑无需 Vue 即可测试。
import type { EditorDoc, RestoredVersion, Screen } from './types'
import { publishFindingPriority } from './publishChecks'

export function blankSceneText(): string {
  return JSON.stringify({ schemaVersion: 1, canvas: { width: 1280, height: 720 }, mode: 'editable', layers: [{ id: 'main' }], assets: [], objects: [] }, null, 2)
}

export function sceneText(scene: unknown): string {
  return JSON.stringify(scene, null, 2)
}

// Compare immutable JSON without serializing it. Shared branches exit in O(1);
// a visual undo to the saved document also clears the dirty indicator.
export function sameSceneJson(left: unknown, right: unknown): boolean {
  if (left === right) return true
  if (!left || !right || typeof left !== 'object' || typeof right !== 'object') return false
  if (Array.isArray(left) || Array.isArray(right)) {
    if (!Array.isArray(left) || !Array.isArray(right) || left.length !== right.length) return false
    for (let i = 0; i < left.length; i++) if (!sameSceneJson(left[i], right[i])) return false
    return true
  }
  const a = left as Record<string, unknown>, b = right as Record<string, unknown>
  const keys = Object.keys(a), other = Object.keys(b)
  if (keys.length !== other.length) return false
  return keys.every((key, i) => key === other[i] && sameSceneJson(a[key], b[key]))
}

export type EditorDraftState = Pick<EditorDoc, 'scene' | 'savedScene' | 'text' | 'jsonDirty' | 'dirty' | 'stale'>

export function createEditorDoc(screen: Screen, scene: unknown): EditorDoc {
  return { id: screen.id, name: screen.name, scene, text: null, savedScene: scene, jsonDirty: false, dirty: false, version: screen.version, draftVersionId: screen.draftVersionId, publishedVersionId: screen.publishedVersionId, stale: false }
}

export function updatedEditorDoc(doc: EditorDoc, screen: Screen | null | undefined, snapshot: EditorDraftState): EditorDoc {
  return { ...doc, ...snapshot,
    ...(screen ? { version: screen.version, draftVersionId: screen.draftVersionId, publishedVersionId: screen.publishedVersionId, name: screen.name } : {}),
  }
}

export function editorHasUnsavedChanges(docs: EditorDoc[], activeDocId: string, activeDirty: boolean, editorPending: boolean): boolean {
  return editorPending || (!!activeDocId && activeDirty) || docs.some(doc => doc.id !== activeDocId && doc.dirty)
}

export function selectedHasUnsavedChanges(selected: Screen | null, dirty: boolean, editorPending: boolean): boolean {
  return !!selected && (dirty || editorPending)
}

export function draftSnapshotMatches(draft: { versionId: string; screenVersion: number }, screen: Screen): boolean {
  return draft.versionId === screen.draftVersionId && draft.screenVersion === screen.version
}

export function saveSnapshotMatches(current: Screen | null | undefined, expectedVersion: number, versionId: string): current is Screen {
  return !!current && current.version === expectedVersion + 1 && current.draftVersionId === versionId
}

export function publishSnapshotMatches(current: Screen | null | undefined, expectedVersion: number, draftVersionId: string): current is Screen {
  return !!current && current.version === expectedVersion + 1 && current.publishedVersionId === draftVersionId
}

export function unpublishSnapshotMatches(current: Screen | null | undefined, expectedVersion: number): current is Screen {
  return !!current && current.version === expectedVersion + 1 && !current.publishedVersionId
}

export function restoreSnapshotMatches(current: Screen | null | undefined, result: RestoredVersion): current is Screen {
  return !!current && current.version === result.screenVersion && current.draftVersionId === result.versionId
}

export function restoredDraftMatches(draft: { versionId: string; screenVersion: number }, result: RestoredVersion, unchangedText: boolean): boolean {
  return draft.versionId === result.versionId && draft.screenVersion === result.screenVersion && unchangedText
}

const maxPublishWarningGroups = 8

function boundedWarningText(value: unknown, limit: number): string {
  if (typeof value !== 'string') return ''
  // A warning supplied by the server occupies one line in the native dialog.
  const text = value.slice(0, limit).replace(/\s+/g, ' ').trim()
  return value.length > limit ? text + '…' : text
}

export function publishWarningConfirmText(details: unknown): string {
  type Group = { code: string; message: string; count: number; objectId: string; pointId: string }
  const groups = new Map<string, Group>()
  if (Array.isArray(details)) {
    for (const value of details) {
      if (!value || typeof value !== 'object' || Array.isArray(value)) continue
      const warning = value as Record<string, unknown>
      const code = boundedWarningText(warning.code, 64)
      const message = boundedWarningText(warning.message, 128) || code || '警告'
      const key = code.length + ':' + code + message
      let group = groups.get(key)
      if (!group) {
        group = { code, message, count: 0, objectId: '', pointId: '' }
        groups.set(key, group)
      }
      group.count += 1
      if (!group.objectId && !group.pointId) {
        group.objectId = boundedWarningText(warning.objectId, 48)
        group.pointId = boundedWarningText(warning.pointId, 48)
      }
    }
  }
  // Source review stays visible even if a complex drawing has many other
  // findings. Routine unbound shapes can never push out actionable warnings.
  const ordered = [...groups.values()]
  const source = ordered.filter(group => publishFindingPriority(group.code) === 'source')
  const actionable = ordered.filter(group => publishFindingPriority(group.code) === 'review')
  const routine = ordered.filter(group => publishFindingPriority(group.code) === 'routine')
  const head = [...source, ...actionable].slice(0, maxPublishWarningGroups - (routine.length ? 1 : 0))
  const shown = [...head, ...routine.slice(0, maxPublishWarningGroups - head.length)]
  const lines = shown.map(({ message, count, objectId, pointId }) => {
    const location = [objectId && `图元 ${objectId}`, pointId && `测点 ${pointId}`].filter(Boolean).join('，')
    return `· ${message}${count > 1 ? `（${count} 条）` : ''}${location ? `（${count > 1 ? '如 ' : ''}${location}）` : ''}`
  })
  const omitted = ordered.length - shown.length
  if (omitted) lines.push(`另有 ${omitted} 类警告未展开；如需核对，请取消发布并检查图纸。`)
  const text = lines.length ? lines.join('\n') : '（无详情）'
  return `发布前检查发现以下警告：\n${text}\n\n仍要发布？`
}
