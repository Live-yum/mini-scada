// Single-screen editor import: uploads one MGP/HT/ZIP to POST /screens/:id/import
// and polls the task until it settles. This replaces the four-step import
// wizard for the common "open screen -> import source -> edit" flow.
//
// Stale-response guards: every call bumps a generation counter and attaches an
// AbortController, so superseding imports or an aborted run never write their
// outcome into the editor state.
import { ref } from 'vue'
import { request, upload } from '../../shared/api/client'

export type ScreenImportPhase = 'idle' | 'uploading' | 'converting' | 'committing' | 'done' | 'error' | 'cancelled'

export interface ScreenImportOutcome {
  status: 'completed' | 'failed' | 'cancelled'
  draftVersionId: string
  screenVersion: number
  batchId: string
  error: string
  diagnosticSummary: Record<string, number> | null
}

export interface BatchImportResultFile {
  file: string
  name?: string
  status: string
  message?: string
  screenId?: string
  versionId?: string
}

export interface BatchImportOutcome {
  status: 'completed' | 'failed' | 'cancelled'
  error: string
  created: number
  failed: number
  results: BatchImportResultFile[]
}

export interface ScreenImportOptions {
  mode?: string
  expectedVersion: number
  replace?: boolean
  width?: number
  height?: number
}

interface ImportTaskPayload {
  id: string
  status: string
  stage?: string
  batchId?: string
  draftVersionId?: string
  screenVersion?: number
  error?: string
  diagnosticSummary?: Record<string, number>
}

const POLL_INTERVAL_MS = 500

function sleep(ms: number): Promise<void> {
  return new Promise(resolve => setTimeout(resolve, ms))
}

export function useScreenImport() {
  const phase = ref<ScreenImportPhase>('idle')
  const error = ref('')
  const summary = ref<Record<string, number> | null>(null)
  const taskId = ref('')
  let generation = 0
  let controller: AbortController | null = null

  const settled = (status: ScreenImportOutcome['status'], message: string, extra: Partial<ScreenImportOutcome> = {}): ScreenImportOutcome => ({
    status,
    draftVersionId: extra.draftVersionId || '',
    screenVersion: extra.screenVersion || 0,
    batchId: extra.batchId || '',
    error: message,
    diagnosticSummary: extra.diagnosticSummary ?? null,
  })

  async function importToScreen(screenId: string, file: File, options: ScreenImportOptions): Promise<ScreenImportOutcome> {
    const gen = ++generation
    controller = new AbortController()
    const signal = controller.signal
    phase.value = 'uploading'
    error.value = ''
    summary.value = null
    taskId.value = ''
    try {
      const body = new FormData()
      body.append('file', file, file.name)
      body.append('mode', options.mode || 'editable')
      body.append('expectedVersion', String(options.expectedVersion))
      if (options.replace) body.append('replace', 'true')
      if (options.width) body.append('width', String(options.width))
      if (options.height) body.append('height', String(options.height))
      const created = await upload<{ id: string; targetScreenId: string }>(`/screens/${encodeURIComponent(screenId)}/import`, body, signal)
      if (gen !== generation) return settled('cancelled', '导入已被新的操作取代')
      taskId.value = created.id
      for (;;) {
        await sleep(POLL_INTERVAL_MS)
        if (gen !== generation) return settled('cancelled', '导入已被新的操作取代')
        const task = await request<ImportTaskPayload>(`/import-tasks/${encodeURIComponent(created.id)}`, 'GET', undefined, signal)
        if (gen !== generation) return settled('cancelled', '导入已被新的操作取代')
        if (task.stage === 'converting') phase.value = 'converting'
        else if (task.stage === 'committing') phase.value = 'committing'
        if (task.status === 'completed') {
          phase.value = 'done'
          summary.value = task.diagnosticSummary ?? null
          return settled('completed', '', {
            draftVersionId: task.draftVersionId,
            screenVersion: task.screenVersion,
            batchId: task.batchId,
            diagnosticSummary: task.diagnosticSummary ?? null,
          })
        }
        if (task.status === 'failed' || task.status === 'cancelled') {
          phase.value = task.status === 'cancelled' ? 'cancelled' : 'error'
          const message = task.error || (task.status === 'cancelled' ? '任务已取消' : '导入失败')
          error.value = message
          return settled(task.status, message, { batchId: task.batchId, diagnosticSummary: task.diagnosticSummary ?? null })
        }
      }
    } catch (e) {
      if (gen !== generation) return settled('cancelled', '导入已被新的操作取代')
      phase.value = signal.aborted ? 'cancelled' : 'error'
      const message = signal.aborted ? '导入已取消' : (e instanceof Error ? e.message : '导入失败')
      error.value = message
      return settled(signal.aborted ? 'cancelled' : 'failed', message)
    }
  }

  // cancelImport aborts the local poller and asks the server to cancel the task.
  async function cancelImport(): Promise<void> {
    const id = taskId.value
    controller?.abort()
    if (!id) return
    try {
      await request(`/import-tasks/${encodeURIComponent(id)}`, 'DELETE')
    } catch { /* best effort: the run aborts locally either way */ }
  }

  // importBatch creates one new screen per file (画面管理「从文件新建」)。
  async function importBatch(files: File[], options: { mode?: string; folderId?: string; conflict?: string } = {}): Promise<BatchImportOutcome> {
    const gen = ++generation
    controller = new AbortController()
    const signal = controller.signal
    phase.value = 'uploading'
    error.value = ''
    summary.value = null
    taskId.value = ''
    const settle = (status: BatchImportOutcome['status'], message: string, created = 0, failed = 0, results: BatchImportResultFile[] = []): BatchImportOutcome => ({ status, error: message, created, failed, results })
    try {
      const body = new FormData()
      for (const file of files) body.append('files', file, file.name)
      if (options.mode) body.append('mode', options.mode)
      if (options.folderId) body.append('folderId', options.folderId)
      body.append('conflict', options.conflict || 'rename')
      const created = await upload<{ id: string }>(`/screens/import-batch`, body, signal)
      if (gen !== generation) return settle('cancelled', '导入已被新的操作取代')
      taskId.value = created.id
      for (;;) {
        await sleep(POLL_INTERVAL_MS)
        if (gen !== generation) return settle('cancelled', '导入已被新的操作取代')
        const task = await request<ImportTaskPayload & { result?: { created?: number; failed?: number; results?: BatchImportResultFile[] } }>(`/import-tasks/${encodeURIComponent(created.id)}`, 'GET', undefined, signal)
        if (gen !== generation) return settle('cancelled', '导入已被新的操作取代')
        if (task.stage === 'converting') phase.value = 'converting'
        else if (task.stage === 'committing') phase.value = 'committing'
        if (task.status === 'completed') {
          phase.value = 'done'
          return settle('completed', '', task.result?.created ?? 0, task.result?.failed ?? 0, task.result?.results ?? [])
        }
        if (task.status === 'failed' || task.status === 'cancelled') {
          phase.value = task.status === 'cancelled' ? 'cancelled' : 'error'
          const message = task.error || (task.status === 'cancelled' ? '任务已取消' : '批量导入失败')
          error.value = message
          return settle(task.status, message, task.result?.created ?? 0, task.result?.failed ?? 0, task.result?.results ?? [])
        }
      }
    } catch (e) {
      if (gen !== generation) return settle('cancelled', '导入已被新的操作取代')
      phase.value = signal.aborted ? 'cancelled' : 'error'
      const message = signal.aborted ? '导入已取消' : (e instanceof Error ? e.message : '批量导入失败')
      error.value = message
      return settle(signal.aborted ? 'cancelled' : 'failed', message)
    }
  }

  function reset(): void {
    generation++
    controller?.abort()
    controller = null
    phase.value = 'idle'
    error.value = ''
    summary.value = null
    taskId.value = ''
  }

  return { phase, error, summary, taskId, importToScreen, importBatch, cancelImport, reset }
}
