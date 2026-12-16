import { afterEach, expect, it, vi } from 'vitest'
import { request, upload } from '../src/shared/api/client'
import { useScreenImport } from '../src/features/screens/useScreenImport'

vi.mock('../src/shared/api/client', () => ({ request: vi.fn(), upload: vi.fn() }))

const drawing = () => [new File(['{}'], 'synthetic-screen.json', { type: 'application/json' })]
afterEach(() => {
  vi.useRealTimers()
  vi.resetAllMocks()
})

it('stops waiting for an unacknowledged upload without claiming server rollback', async () => {
  upload.mockImplementation((_path, _body, signal) => new Promise((_resolve, reject) => {
    signal.addEventListener('abort', () => reject(new DOMException('aborted', 'AbortError')), { once: true })
  }))
  const importer = useScreenImport()
  const batch = importer.importBatch(drawing())
  expect(importer.phase.value).toBe('uploading')
  await importer.cancelImport()
  await expect(batch).resolves.toMatchObject({ status: 'cancelled', error: expect.stringContaining('服务器导入结果未确认') })
  expect(request).not.toHaveBeenCalled()
  expect(importer.cancelling.value).toBe(false)
})

it('requests cancellation at most once for an acknowledged task and reports unknown results after failure', async () => {
  vi.useFakeTimers()
  upload.mockResolvedValue({ id: 'synthetic-task' })
  request.mockImplementation(async (_path, method, _body, signal) => {
    if (method === 'DELETE') throw Error('synthetic cancellation response lost')
    if (signal?.aborted) throw new DOMException('aborted', 'AbortError')
    return { status: 'running', stage: 'converting' }
  })
  const importer = useScreenImport()
  const batch = importer.importBatch(drawing())
  await vi.advanceTimersByTimeAsync(500)
  expect(importer.phase.value).toBe('converting')
  await Promise.all([importer.cancelImport(), importer.cancelImport()])
  expect(importer.cancelling.value).toBe(true)
  expect(request.mock.calls.filter(([, method]) => method === 'DELETE')).toEqual([['/import-tasks/synthetic-task', 'DELETE']])
  await vi.advanceTimersByTimeAsync(500)
  await expect(batch).resolves.toMatchObject({ status: 'cancelled', error: expect.stringContaining('请刷新画面列表核对') })
  expect(importer.phase.value).toBe('cancelled')
  expect(importer.cancelling.value).toBe(false)
})
