// Editor and screen manager both create independent drafts, never targeting an open screen.
import { ref } from 'vue'
import { request, upload } from '../../shared/api/client'

export type ScreenImportPhase = 'idle' | 'uploading' | 'converting' | 'committing' | 'done' | 'error' | 'cancelled'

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

interface ImportTaskPayload {
  id: string
  status: string
  stage?: string
  error?: string
}

const POLL_INTERVAL_MS = 500

function sleep(ms: number): Promise<void> {
  return new Promise(resolve => setTimeout(resolve, ms))
}

export function useScreenImport() {
  const phase = ref<ScreenImportPhase>('idle')
  const error = ref('')
  const taskId = ref('')
  const cancelling = ref(false)
  let generation = 0
  let controller: AbortController | null = null

  // Stopping local tracking is immediate. The existing DELETE is a
  // best-effort cancellation request, never an undo or proof of rollback.
  async function cancelImport(): Promise<void> {
    const current = controller
    if (!current || current.signal.aborted || cancelling.value) return
    const id = taskId.value
    cancelling.value = true
    try {
      current.abort()
      if (id) await request(`/import-tasks/${encodeURIComponent(id)}`, 'DELETE')
    } catch { /* the task may already have completed or the result be unknown */ }
  }

  // importBatch creates one new screen per file (画面管理「从文件新建」)。
  async function importBatch(files: File[], options: { mode?: string; folderId?: string; conflict?: string } = {}): Promise<BatchImportOutcome> {
    const gen = ++generation
    controller = new AbortController()
    const signal = controller.signal
    cancelling.value = false
    phase.value = 'uploading'
    error.value = ''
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
      const message = signal.aborted ? '已停止等待，服务器导入结果未确认。请刷新画面列表核对，不要重复导入。' : (e instanceof Error ? e.message : '批量导入失败')
      error.value = message
      return settle(signal.aborted ? 'cancelled' : 'failed', message)
    } finally {
      if (gen === generation) cancelling.value = false
    }
  }

  function reset(): void {
    generation++
    controller?.abort()
    controller = null
    phase.value = 'idle'
    cancelling.value = false
    error.value = ''
    taskId.value = ''
  }

  return { phase, error, taskId, cancelling, importBatch, cancelImport, reset }
}
