// 共享编辑器页面上下文：Screens.vue 的画面/草稿状态在此集中声明，
// useEditorDocuments / useScreenDraft / useScreenPublish 通过同一 ctx 读写，
// 避免各组合函数各自持有模块级可变状态。
import { computed, reactive, ref, shallowRef, type ComputedRef, type Ref } from 'vue'
import { request, type Page } from '../../shared/api/client'
import { collectAllScreens, fetchScreenById, mergeEditorCatalog, screenDetailPath, screenListQuery, upsertScreen } from './screensList'
import { sameSceneJson } from './screensDraft'
import type { Folder, Screen } from './types'

export interface ScreensEditorContext {
  screens: Ref<Screen[]>
  selected: Ref<Screen | null>
  text: Ref<string | null>
  savedScene: Ref<unknown>
  draftDirty: ComputedRef<boolean>
  jsonDirty: Ref<boolean>
  draftPreview: Ref<unknown>
  publishedPreview: Ref<unknown>
  pendingInputs: Set<string>
  editorPending: ComputedRef<boolean>
  versionStale: Ref<boolean>
  busy: Ref<boolean>
  error: Ref<string>
  notice: Ref<string>
  execute: (fn: () => Promise<void>) => Promise<void>
  load: (options?: { signal?: AbortSignal; openIds?: () => ReadonlySet<string> }) => Promise<void>
}

export function createScreensEditorContext() {
  const screens = ref<Screen[]>([])
  const selected = ref<Screen | null>(null)
  const error = ref('')
  const notice = ref('')
  const busy = ref(false)
  const text = ref<string | null>(null)
  const savedScene = shallowRef<unknown>(null)
  const jsonDirty = ref(false)
  const draftPreview = shallowRef<unknown>(null)
  const draftDirty = computed(() => jsonDirty.value || !sameSceneJson(draftPreview.value, savedScene.value))
  const publishedPreview = ref<unknown>(null)
  const pendingInputs = reactive(new Set<string>())
  const versionStale = ref(false)
  const editorPending = computed(() => pendingInputs.size > 0)
  async function execute(fn: () => Promise<void>) {
    if (busy.value) return
    busy.value = true; error.value = ''; notice.value = ''
    try { await fn() } catch (e) { error.value = e instanceof Error ? e.message : '请求失败' } finally { busy.value = false }
  }
  async function load(options?: Parameters<ScreensEditorContext['load']>[0]) {
    const { signal, openIds } = options ?? {}
    const loaded = await collectAllScreens(query => request<Page<Screen>>(screenListQuery(query), 'GET', undefined, signal))
    if (signal?.aborted) return
    screens.value = openIds ? mergeEditorCatalog(loaded.items, screens.value, openIds()) : loaded.items
  }
  const ctx: ScreensEditorContext = {
    screens, selected, text, savedScene, draftDirty, jsonDirty, draftPreview, publishedPreview,
    pendingInputs, editorPending, versionStale, busy, error, notice, execute, load,
  }
  return ctx
}

// fetchScreenRow / rememberScreen 是页面级画面读取与列表回写，多个流程共用。
export async function fetchScreenRow(id: string): Promise<Screen> {
  return fetchScreenById(screenId => request<Screen>(screenDetailPath(screenId)), id)
}

export function rememberScreen(ctx: ScreensEditorContext, current: Screen) {
  ctx.screens.value = upsertScreen(ctx.screens.value, current)
}

export interface FolderState {
  folders: Ref<Folder[]>
  loadFolders: (signal?: AbortSignal) => Promise<void>
}

export function createFolderState(): FolderState {
  const folders = ref<Folder[]>([])
  async function loadFolders(signal?: AbortSignal) {
    const page = await request<{ items: Folder[] }>('/screens/folders', 'GET', undefined, signal)
    if (!signal?.aborted) folders.value = page.items
  }
  return { folders, loadFolders }
}
