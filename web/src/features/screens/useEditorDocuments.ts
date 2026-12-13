// 多文档标签管理（计划 §4.3 的 useEditorDocuments）：打开/切换/关闭画面文档、
// 激活文档与草稿状态同步。页面级 Screens.vue 只做装配。
import { computed, ref, type Ref } from 'vue'
import type { Router } from 'vue-router'
import { request } from '../../shared/api/client'
import { confirmDiscardScene } from './draftGuard'
import { blankSceneText, createEditorDoc, draftSnapshotMatches, updatedEditorDoc } from './screensDraft'
import { fetchScreenRow, rememberScreen, type ScreensEditorContext } from './screensEditorContext'
import { screenRoute } from './screensList'
import type { EditorDoc, Screen } from './types'

export interface EditorDocumentsDeps {
  ctx: ScreensEditorContext
  router: Router
}

export function useEditorDocuments({ ctx, router }: EditorDocumentsDeps) {
  const openDocs = ref<EditorDoc[]>([])
  const activeDocId = ref('')
  const activeDoc = computed(() => openDocs.value.find(d => d.id === activeDocId.value))
  let authorizedRoute = ''
  function isAuthorizedDocumentRoute(path: string) { return authorizedRoute !== '' && authorizedRoute === path }
  async function navigateDocument(path: string, push = false) {
    authorizedRoute = path
    try { await (push ? router.push(path) : router.replace(path)) }
    finally { if (authorizedRoute === path) authorizedRoute = '' }
  }

  function updateActiveDoc(screen: Screen | undefined) {
    const doc = activeDoc.value
    if (!doc) return
    openDocs.value = openDocs.value.map(item => item.id === doc.id
      ? updatedEditorDoc(item, screen || null, { text: ctx.text.value, savedScene: ctx.savedScene.value, scene: ctx.draftPreview.value, jsonDirty: ctx.jsonDirty.value, dirty: ctx.draftDirty.value, stale: ctx.versionStale.value })
      : item)
  }
  function snapshotActiveDoc() {
    const doc = activeDoc.value
    if (!doc) return
    updateActiveDoc(ctx.screens.value.find(s => s.id === doc.id))
  }
  function syncActiveDocFromScreen() {
    const doc = activeDoc.value
    if (!doc) return
    updateActiveDoc(ctx.screens.value.find(s => s.id === doc.id))
  }
  function activateDoc(doc: EditorDoc) {
    activeDocId.value = doc.id
    ctx.selected.value = (ctx.screens.value.find(s => s.id === doc.id) || null) as Screen | null
    ctx.text.value = doc.text
    ctx.savedScene.value = doc.savedScene
    ctx.draftPreview.value = doc.scene
    ctx.publishedPreview.value = null
    ctx.versionStale.value = doc.stale
    ctx.jsonDirty.value = doc.jsonDirty
    ctx.pendingInputs.clear()
  }
  async function openDocById(id: string) {
    if (ctx.busy.value || activeDoc.value?.id === id) return
    if (!confirmDiscardScene()) return
    let loaded = false
    await ctx.execute(async () => {
      const current = await fetchScreenRow(id)
      let scene: unknown = JSON.parse(blankSceneText())
      if (current.draftVersionId) {
        const draft = await request<{ scene: unknown; versionId: string; screenVersion: number }>(`/screens/${current.id}/draft`)
        if (!draftSnapshotMatches(draft, current)) throw Error('画面在读取时已变化，请重新打开')
        scene = draft.scene
      }
      snapshotActiveDoc()
      const doc = createEditorDoc(current, scene)
      rememberScreen(ctx, current)
      openDocs.value = [...openDocs.value.filter(d => d.id !== doc.id), doc]
      activateDoc(doc)
      loaded = true
    })
    if (loaded && activeDocId.value === id) await navigateDocument(screenRoute('edit', id))
  }
  async function switchDoc(id: string) {
    if (ctx.busy.value || activeDoc.value?.id === id) return
    const target = openDocs.value.find(d => d.id === id)
    if (!target || !confirmDiscardScene()) return
    snapshotActiveDoc()
    const current = ctx.screens.value.find(s => s.id === id)
    if (current) ctx.selected.value = current as Screen
    activateDoc(target)
    await navigateDocument(screenRoute('edit', id))
  }
  function closeDoc(id: string) {
    if (ctx.busy.value) return
    const index = openDocs.value.findIndex(d => d.id === id)
    if (index < 0 || !confirmDiscardScene()) return
    const wasActive = activeDocId.value === id
    openDocs.value = openDocs.value.filter(d => d.id !== id)
    if (!wasActive) return
    const next = openDocs.value[Math.max(0, index - 1)]
    if (next) {
      activateDoc(next)
      void navigateDocument(screenRoute('edit', next.id))
    } else {
      activeDocId.value = ''
      ctx.selected.value = null
      ctx.text.value = null
      ctx.savedScene.value = null
      ctx.jsonDirty.value = false
      ctx.draftPreview.value = null
      void navigateDocument('/screens', true)
    }
  }
  return {
    openDocs, activeDocId, activeDoc,
    updateActiveDoc, snapshotActiveDoc, syncActiveDocFromScreen,
    activateDoc, openDocById, switchDoc, closeDoc, isAuthorizedDocumentRoute,
  }
}

export type EditorDocuments = ReturnType<typeof useEditorDocuments>
