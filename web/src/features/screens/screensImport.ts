// 画面导入工作流的纯请求/响应辅助函数。不依赖 Vue、DOM 或 fetch，
// Node 测试可直接调用。
import type { ImportedScreen, ScreenCommitResult, Stage } from './types'

export const MAX_BATCH_COMMIT: number = 100
export const COMMIT_PART_SIZE: number = 100

const BATCH_ID = /^[0-9a-f]{32}$/

export function isValidVersion(value: unknown): boolean {
  return Number.isSafeInteger(value) && (value as number) >= 1
}

export function isValidBatchId(value: unknown): boolean {
  return typeof value === 'string' && BATCH_ID.test(value)
}

export function normalizeStage(stage: Stage): Stage {
  const screens = Array.isArray(stage.screens) ? stage.screens : []
  return {
    ...stage,
    screens: screens.map((screen, index) => ({ ...screen, slug: `import-${index + 1}`, include: true, conflict: 'fail' })),
  }
}

export function validateRestoredStage(result: unknown, id: string): Stage {
  const value = result as Stage
  if (!result || value.id !== id || !isValidVersion(value.version) || !Array.isArray(value.screens)) throw Error('暂存批次响应无效')
  return result as Stage
}

export function previewScreens(result: { screens?: ImportedScreen[] }, fileName: string): ImportedScreen[] {
  return Array.isArray(result.screens) ? result.screens : [{ path: fileName, result: result as unknown as ImportedScreen['result'] }]
}

export function stageCommitScreens(stage: Stage): Array<{ id: string; name: string; slug: string }> {
  return stage.screens.filter(screen => screen.include).map(screen => ({ id: screen.id, name: screen.name, slug: screen.slug }))
}

// 恢复的批次会报告已持久化的逐画面状态。只有仍为 "staged" 的画面可以再次提交；
// 已提交/失败/跳过的画面绝不能重复提交（API 会拒绝，且会重复操作员的复核）。
export function stageScreenIsStaged(screen: object | null | undefined): boolean {
  const status = screen ? (screen as { status?: unknown }).status : undefined
  return !screen || typeof status !== 'string' || status === 'staged'
}

// PerScreenCommitChoice is the per-screen commit payload. Overwrite entries
// carry expectedScreenVersion so the server can refuse to clobber a draft that
// changed after this client last read it (CAS on the target screen).
export interface PerScreenCommitChoice {
  id: string
  name: string
  slug: string
  nameConflict: string
  sourcePath?: string
  expectedScreenVersion?: number
}

export function stagePerScreenCommitScreens(stage: Stage, options: { pendingOnly?: boolean; screenVersionBySlug?: (slug: string) => number | undefined } = {}): PerScreenCommitChoice[] {
  const { pendingOnly = false, screenVersionBySlug } = options
  return stage.screens
    .filter(screen => screen.include && (!pendingOnly || stageScreenIsStaged(screen)))
    .map(screen => {
      const choice: PerScreenCommitChoice = { id: screen.id, name: screen.name, slug: screen.slug, nameConflict: screen.conflict, sourcePath: screen.sourcePath }
      if (screen.conflict === 'overwrite') {
        const version = screenVersionBySlug ? screenVersionBySlug(screen.slug) : undefined
        if (Number.isSafeInteger(version) && (version as number) >= 0) choice.expectedScreenVersion = version
      }
      return choice
    })
}

export function requireChosenScreens<T>(chosen: T[]): T[] {
  if (!chosen.length) throw Error('请至少选择一个画面')
  return chosen
}

export function requireBatchChosenScreens<T>(chosen: T[]): T[] {
  requireChosenScreens(chosen)
  if (chosen.length > MAX_BATCH_COMMIT) throw Error('整批提交最多 100 个画面，请使用逐画面提交（自动分批）')
  return chosen
}

export function commitPartTotal(count: number): number {
  return Math.ceil(count / COMMIT_PART_SIZE)
}

export function commitPartSlice<T>(chosen: T[], part: number): T[] {
  return chosen.slice((part - 1) * COMMIT_PART_SIZE, part * COMMIT_PART_SIZE)
}

export interface PerScreenCommitResponse {
  version: number
  screens: ScreenCommitResult[]
  committed: number
  failed: number
  skipped?: number
  final?: boolean
}

export function validatePerScreenCommitResponse(result: unknown, expectedVersion: number): result is PerScreenCommitResponse {
  const value = result as Partial<PerScreenCommitResponse>
  return !!result
    && Number.isSafeInteger(value.version)
    && value.version === expectedVersion + 1
    && Array.isArray(value.screens)
    && Number.isSafeInteger(value.committed)
    && Number.isSafeInteger(value.failed)
    && !value.screens.some(item => !item || typeof item.id !== 'string' || (item.status !== 'committed' && item.status !== 'failed' && item.status !== 'skipped'))
}

export function validateStageCancelResponse(result: unknown, expectedVersion: number): boolean {
  const value = result as { version?: unknown }
  return !!result && Number.isSafeInteger(value.version) && value.version === expectedVersion + 1
}

export interface RetryBatchResponse { batchId: string; screenId: string; version: number }

export function validateRetryResponse(result: unknown): result is RetryBatchResponse {
  const value = result as Partial<RetryBatchResponse>
  return !!result && isValidBatchId(value.batchId)
}

export function remainingStageScreens<T extends { id: string }>(screens: T[], cancelledId: string): T[] {
  return screens.filter(screen => screen.id !== cancelledId)
}


// ---------- D07：逐画面提交记录 ----------
// 逐画面提交响应是瞬态的，但暂存预览清除后（以及刷新后）操作员仍需要结果。
// 记录很小、可 JSON 序列化，且每次读取都校验；既有 GET /imports/:id 端点
// 是稍后核对记录的权威来源。
export const IMPORT_COMMIT_STORAGE_KEY: string = 'mini-scada.import-commit-result.v1'
export const MAX_COMMIT_RECORD_SCREENS: number = 100
export const MAX_COMMIT_MESSAGE: number = 500

export type CommitScreenStatus = 'pending' | 'committed' | 'failed' | 'skipped' | 'cancelled' | 'retried'

export interface CommitScreenResult {
  id: string
  name: string
  slug: string
  sourcePath: string
  status: CommitScreenStatus
  message: string
  screenId: string
  versionId: string
}

export type CommitRecordStatus = 'in-progress' | 'interrupted' | 'committed' | 'cancelled'

export interface CommitRecord {
  batchId: string
  version: number
  folderId: string
  startedMs: number
  updatedMs: number
  partIndex: number
  partTotal: number
  status: CommitRecordStatus
  serverStatus: string
  stale: boolean
  lastError: string
  screens: CommitScreenResult[]
}

export interface CommitRecordCounts { committed: number; failed: number; skipped: number; pending: number; retried: number; cancelled: number }

export interface ServerBatchScreen { id: string; status: string; sourcePath?: string; name?: string; diagnostics?: unknown[] }

export interface ServerBatchStatus { id: string; status: string; version: number; screens: ServerBatchScreen[] }

const COMMIT_SCREEN_STATUSES: CommitScreenStatus[] = ['pending', 'committed', 'failed', 'skipped', 'cancelled', 'retried']
const COMMIT_RECORD_STATUSES: CommitRecordStatus[] = ['in-progress', 'interrupted', 'committed', 'cancelled']
const SERVER_SCREEN_STATUS: Record<string, CommitScreenStatus> = { staged: 'pending', committed: 'committed', failed: 'failed', skipped: 'skipped', cancelled: 'cancelled', retried: 'retried' }

const boundedText = (value: unknown, limit: number): string => typeof value === 'string' ? value.slice(0, limit) : ''
const boundedId = (value: unknown): string => typeof value === 'string' && BATCH_ID.test(value) ? value : ''
const safeCount = (value: unknown, fallback = 0): number => Number.isSafeInteger(value) && (value as number) >= 0 ? value as number : fallback

export function commitRecordCounts(screens: unknown): CommitRecordCounts {
  const counts: CommitRecordCounts = { committed: 0, failed: 0, skipped: 0, pending: 0, retried: 0, cancelled: 0 }
  for (const screen of Array.isArray(screens) ? screens as unknown[] : []) {
    const status = screen && (screen as { status?: unknown }).status
    if (typeof status === 'string' && Object.prototype.hasOwnProperty.call(counts, status) && typeof counts[status as CommitScreenStatus] === 'number') counts[status as CommitScreenStatus]++
  }
  return counts
}

interface CommitAttemptInput {
  batchId: string
  version: number
  screens: Array<{ id: string; name?: string; slug?: string; sourcePath?: string }>
  folderId?: string
  now?: number
}

// createCommitRecord 在首个请求前快照已选画面，这样崩溃/中断后仍能说明
// 哪些画面处于进行中。
export function createCommitRecord({ batchId, version, screens, folderId = '', now = Date.now() }: CommitAttemptInput): CommitRecord | null {
  if (!isValidBatchId(batchId) || !isValidVersion(version)) return null
  if (!Array.isArray(screens) || screens.length === 0 || screens.length > MAX_COMMIT_RECORD_SCREENS) return null
  const rows: CommitScreenResult[] = []
  for (const screen of screens) {
    const id = boundedId(screen && screen.id)
    if (!id) return null
    rows.push({
      id,
      name: boundedText(screen.name, 120),
      slug: boundedText(screen.slug, 80),
      sourcePath: boundedText(screen.sourcePath, MAX_COMMIT_MESSAGE),
      status: 'pending', message: '', screenId: '', versionId: '',
    })
  }
  return {
    batchId, version, folderId: boundedId(folderId),
    startedMs: now, updatedMs: now, partIndex: 0, partTotal: commitPartTotal(rows.length),
    status: 'in-progress', serverStatus: 'staged', stale: false, lastError: '', screens: rows,
  }
}

// prepareCommitAttempt 保留此前已提交/失败的记录行，同时重置正在（重新）提交的
// 画面，这样继续批次时不会丢失操作员已看到的成功结果。
export function prepareCommitAttempt(record: CommitRecord | null, { batchId, version, screens, folderId = '', now = Date.now() }: CommitAttemptInput): CommitRecord | null {
  if (!isValidBatchId(batchId) || !isValidVersion(version)) return null
  if (!Array.isArray(screens) || screens.length === 0 || screens.length > MAX_COMMIT_RECORD_SCREENS) return null
  const wanted = new Map<string, { id: string; name?: string; slug?: string; sourcePath?: string }>()
  for (const screen of screens) {
    const id = boundedId(screen && screen.id)
    if (!id) return null
    wanted.set(id, screen)
  }
  if (!record || record.batchId !== batchId || !Array.isArray(record.screens) || !record.screens.length) {
    return createCommitRecord({ batchId, version, screens, folderId, now })
  }
  const screensNext: CommitScreenResult[] = record.screens.map((screen): CommitScreenResult => wanted.has(screen.id)
    ? { ...screen, status: 'pending', message: '', screenId: '', versionId: '' }
    : { ...screen })
  for (const [id, screen] of wanted) {
    if (screensNext.some(item => item.id === id)) continue
    screensNext.push({ id, name: boundedText(screen.name, 120), slug: boundedText(screen.slug, 80), sourcePath: boundedText(screen.sourcePath, MAX_COMMIT_MESSAGE), status: 'pending', message: '', screenId: '', versionId: '' })
  }
  return {
    ...record,
    version,
    folderId: boundedId(folderId) || record.folderId,
    updatedMs: now,
    partIndex: 0,
    partTotal: commitPartTotal(wanted.size),
    status: 'in-progress',
    stale: false,
    lastError: '',
    screens: screensNext,
  }
}

// applyCommitPart 把一个逐画面分片响应合并进记录。final 标记批次本身已提交；
// 失败画面保持可见/可重试。
export function applyCommitPart(record: CommitRecord, part: { version: number; screens: Array<{ id: string; status?: string; name?: string; message?: string; screenId?: string; versionId?: string }>; final?: boolean }, partIndex: number, partTotal: number, now = Date.now()): CommitRecord | null {
  if (!record || !Array.isArray(record.screens) || !part || !Array.isArray(part.screens)) return null
  const screens = record.screens.map(screen => ({ ...screen }))
  const positions = new Map(screens.map((screen, position) => [screen.id, position]))
  for (const item of part.screens) {
    if (!item || typeof item.id !== 'string') continue
    const position = positions.get(item.id)
    if (position === undefined) continue
    const status: CommitScreenStatus = item.status === 'committed' || item.status === 'failed' || item.status === 'skipped' ? item.status : 'pending'
    screens[position] = {
      ...screens[position],
      status,
      message: boundedText(item.message, MAX_COMMIT_MESSAGE),
      screenId: status === 'committed' ? boundedText(item.screenId, 200) : '',
      versionId: status === 'committed' ? boundedText(item.versionId, 200) : '',
    }
  }
  const final = part.final === true
  return {
    ...record,
    version: isValidVersion(part.version) ? part.version : record.version,
    updatedMs: now,
    partIndex: Number.isSafeInteger(partIndex) ? partIndex : record.partIndex,
    partTotal: Number.isSafeInteger(partTotal) && partTotal > 0 ? partTotal : record.partTotal,
    status: final ? 'committed' : 'in-progress',
    serverStatus: final ? 'committed' : (record.serverStatus || 'staged'),
    stale: false,
    lastError: '',
    screens,
  }
}

// markCommitInterrupted 保留已成功的分片并把记录标记为 stale：
// 服务端可能已经应用了失败的那个请求。
export function markCommitInterrupted(record: CommitRecord, failure: unknown, knownVersion?: number, now = Date.now()): CommitRecord | null {
  if (!record) return null
  return {
    ...record,
    version: isValidVersion(knownVersion) ? knownVersion as number : record.version,
    updatedMs: now,
    status: 'interrupted',
    stale: true,
    lastError: boundedText(failure, MAX_COMMIT_MESSAGE) || '提交中断，请刷新服务端状态核对',
  }
}

export function failureMessageFromDiagnostics(diagnostics: unknown): string {
  for (const code of ['COMMIT_FAILED', 'COMMIT_SKIPPED']) {
    const hit = (Array.isArray(diagnostics) ? diagnostics as unknown[] : []).find(item => item && (item as { code?: unknown }).code === code && typeof (item as { message?: unknown }).message === 'string' && (item as { message: string }).message)
    if (hit) return boundedText((hit as { message: unknown }).message, MAX_COMMIT_MESSAGE)
  }
  return ''
}

export function validateServerBatch(result: unknown, batchId: string): result is ServerBatchStatus {
  const value = result as Partial<ServerBatchStatus>
  return !!result
    && typeof result === 'object'
    && value.id === batchId
    && typeof value.status === 'string'
    && /^[a-z][a-z0-9_-]{0,31}$/.test(value.status)
    && isValidVersion(value.version)
    && Array.isArray(value.screens)
    && value.screens.length <= 1000
    && value.screens.every(item => item && typeof item.id === 'string' && typeof item.status === 'string' && Object.prototype.hasOwnProperty.call(SERVER_SCREEN_STATUS, item.status))
}

// reconcileCommitRecord 把权威的 GET /imports/:id 状态合并进持久化记录。
// 记录之外的画面会被有意忽略：批次可以包含操作员选择不纳入本次提交的画面。
export function reconcileCommitRecord(record: CommitRecord, serverBatch: unknown, now = Date.now()): CommitRecord | null {
  if (!record || !validateServerBatch(serverBatch, record.batchId)) return null
  const screens = record.screens.map(screen => ({ ...screen }))
  const positions = new Map(screens.map((screen, position) => [screen.id, position]))
  for (const item of serverBatch.screens) {
    const position = positions.get(item.id)
    if (position === undefined) continue
    const status = SERVER_SCREEN_STATUS[item.status]
    const message = failureMessageFromDiagnostics(item.diagnostics)
    screens[position] = {
      ...screens[position],
      status,
      message: status === 'failed' || status === 'skipped' ? (message || screens[position].message) : '',
    }
  }
  const serverStatus = serverBatch.status
  const status: CommitRecordStatus = serverStatus === 'committed' ? 'committed' : serverStatus === 'cancelled' ? 'cancelled' : 'interrupted'
  return { ...record, version: serverBatch.version, serverStatus, status, stale: false, lastError: '', updatedMs: now, screens }
}

export function resumableCommitScreens(record: CommitRecord | null): CommitScreenResult[] {
  if (!record || record.serverStatus !== 'staged') return []
  return record.screens.filter(screen => screen.status === 'pending')
}

export function retryableCommitScreens(record: CommitRecord | null): CommitScreenResult[] {
  if (!record || record.serverStatus !== 'committed') return []
  return record.screens.filter(screen => screen.status === 'failed')
}

export function resumableStageScreens(stage: Stage, record: CommitRecord | null): Stage['screens'] {
  if (!stage || !Array.isArray(stage.screens)) return []
  const wanted = new Set(resumableCommitScreens(record).map(screen => screen.id))
  return stage.screens.filter(screen => wanted.has(screen.id))
}

export function serializeCommitRecord(record: CommitRecord): string {
  const parsed = parseCommitRecord(record)
  return parsed ? JSON.stringify(parsed) : ''
}

export function parseCommitRecord(raw: unknown): CommitRecord | null {
  let value: unknown = raw
  if (typeof raw === 'string') { try { value = JSON.parse(raw) } catch { return null } }
  if (!value || typeof value !== 'object' || Array.isArray(value)) return null
  const data = value as Record<string, unknown>
  const batchId = boundedId(data.batchId)
  if (!batchId || !isValidVersion(data.version)) return null
  if (!Array.isArray(data.screens) || data.screens.length === 0 || data.screens.length > MAX_COMMIT_RECORD_SCREENS) return null
  const screens: CommitScreenResult[] = []
  for (const item of data.screens as unknown[]) {
    if (!item || typeof item !== 'object' || Array.isArray(item)) return null
    const row = item as Record<string, unknown>
    const id = boundedId(row.id)
    if (!id || !COMMIT_SCREEN_STATUSES.includes(row.status as CommitScreenStatus)) return null
    screens.push({
      id,
      name: boundedText(row.name, 120),
      slug: boundedText(row.slug, 80),
      sourcePath: boundedText(row.sourcePath, MAX_COMMIT_MESSAGE),
      status: row.status as CommitScreenStatus,
      message: boundedText(row.message, MAX_COMMIT_MESSAGE),
      screenId: boundedText(row.screenId, 200),
      versionId: boundedText(row.versionId, 200),
    })
  }
  const serverStatus = ['staged', 'committed', 'cancelled', 'failed'].includes(String(data.serverStatus)) ? String(data.serverStatus) : ''
  return {
    batchId,
    version: data.version as number,
    folderId: boundedId(data.folderId),
    startedMs: safeCount(data.startedMs),
    updatedMs: safeCount(data.updatedMs),
    partIndex: safeCount(data.partIndex),
    partTotal: Math.max(1, safeCount(data.partTotal, commitPartTotal(screens.length))),
    status: COMMIT_RECORD_STATUSES.includes(data.status as CommitRecordStatus) ? data.status as CommitRecordStatus : 'interrupted',
    serverStatus,
    stale: data.stale === true,
    lastError: boundedText(data.lastError, MAX_COMMIT_MESSAGE),
    screens,
  }
}

// 存储访问通过参数注入，使纯辅助函数保持无 DOM 依赖且可在 Node 中测试。
// 本机恢复记录只在有限期内有意义（服务端批次/草稿不受影响）；超过
// COMMIT_RECORD_TTL_MS 的记录在读取时清理（计划 §4.3 退役前的迁移/清理）。
export const COMMIT_RECORD_TTL_MS: number = 24 * 60 * 60 * 1000

export function loadStoredCommitRecord(storage: { getItem(key: string): string | null; removeItem?(key: string): void } | null): CommitRecord | null {
  if (!storage || typeof storage.getItem !== 'function') return null
  try {
    const record = parseCommitRecord(storage.getItem(IMPORT_COMMIT_STORAGE_KEY))
    if (!record) return null
    if (!Number.isSafeInteger(record.updatedMs) || Date.now() - record.updatedMs > COMMIT_RECORD_TTL_MS) {
      if (typeof storage.removeItem === 'function') storage.removeItem(IMPORT_COMMIT_STORAGE_KEY)
      return null
    }
    return record
  } catch { return null }
}

export function storeCommitRecord(storage: { setItem(key: string, value: string): void; removeItem?(key: string): void } | null, record: CommitRecord | null): boolean {
  if (!storage || typeof storage.setItem !== 'function') return false
  try {
    if (!record) {
      if (typeof storage.removeItem === 'function') storage.removeItem(IMPORT_COMMIT_STORAGE_KEY)
      return true
    }
    const serialized = serializeCommitRecord(record)
    if (!serialized) return false
    storage.setItem(IMPORT_COMMIT_STORAGE_KEY, serialized)
    return true
  } catch { return false }
}


// ---------- D08：有界候选页与稳定选择 ----------
// 候选预览一次只加载一个有界页。选择以稳定候选 id 跨页保留；
// 操作员始终能看到选择作用于哪一页（以及总数的哪一段）。
export const CANDIDATE_PAGE_SIZE: number = 100
export const MAX_CANDIDATE_OFFSET: number = 10000
export const MAX_CANDIDATE_SELECTION: number = 1000

const CANDIDATE_ID = /^[0-9a-f]{32}$/

export interface CandidatePageItem { id: string; x?: number | null; y?: number | null; [key: string]: unknown }

export interface CandidatePagePayload { offset: number; items: CandidatePageItem[]; more: boolean; version: number; total?: number | null }

export interface CandidatePageScope { offset: number; page: number; pageSize: number; loaded: number; first: number; last: number; more: boolean; total: number | null; text: string }

export function validateCandidatePage(result: unknown, expectedVersion: number): result is CandidatePagePayload {
  if (!result || typeof result !== 'object' || Array.isArray(result)) return false
  const value = result as Partial<CandidatePagePayload>
  if (!Array.isArray(value.items) || value.items.length > CANDIDATE_PAGE_SIZE) return false
  if (typeof value.more !== 'boolean' || !isValidVersion(value.version) || value.version !== expectedVersion) return false
  if (!Number.isSafeInteger(value.offset) || (value.offset as number) < 0 || (value.offset as number) > MAX_CANDIDATE_OFFSET) return false
  if (value.items.length > 0 && !Number.isSafeInteger(value.offset)) return false
  const seen = new Set<string>()
  for (const item of value.items) {
    if (!item || typeof item !== 'object' || typeof item.id !== 'string' || !CANDIDATE_ID.test(item.id) || seen.has(item.id)) return false
    seen.add(item.id)
    if (item.x !== null && item.x !== undefined && !(typeof item.x === 'number' && Number.isFinite(item.x))) return false
    if (item.y !== null && item.y !== undefined && !(typeof item.y === 'number' && Number.isFinite(item.y))) return false
  }
  return true
}

export function candidatePageScope(offset: unknown, itemCount: unknown, more: unknown, total: unknown): CandidatePageScope {
  const start = Number.isSafeInteger(offset) && (offset as number) >= 0 ? Math.min(offset as number, MAX_CANDIDATE_OFFSET) : 0
  const loaded = Number.isSafeInteger(itemCount) && (itemCount as number) > 0 ? Math.min(itemCount as number, CANDIDATE_PAGE_SIZE) : 0
  const scope = {
    offset: start,
    page: Math.floor(start / CANDIDATE_PAGE_SIZE) + 1,
    pageSize: CANDIDATE_PAGE_SIZE,
    loaded,
    first: loaded > 0 ? start + 1 : 0,
    last: loaded > 0 ? start + loaded : 0,
    more: more === true,
    total: Number.isSafeInteger(total) && (total as number) >= 0 && (total as number) <= 10000000 ? total as number : null,
  }
  return { ...scope, text: candidateScopeText(scope) }
}

export function candidateScopeText(scope: Partial<CandidatePageScope> | null): string {
  if (!scope || !Number.isSafeInteger(scope.page)) return '当前页候选未加载'
  const page = scope.page as number
  const loaded = scope.loaded as number, first = scope.first as number, last = scope.last as number
  const total = scope.total as number | null
  const loadedText = loaded > 0 ? '第 ' + first + '–' + last + ' 条' : '本页无候选'
  const totalText = total === null ? '总数未知' : '共 ' + total + ' 条'
  return '第 ' + page + ' 页 · ' + loadedText + ' · ' + totalText + (scope.more === true ? ' · 还有更多（分页加载）' : '')
}

export function boundCandidateSelection(ids: unknown, limit: number = MAX_CANDIDATE_SELECTION): string[] {
  const next: string[] = []
  const seen = new Set<string>()
  const max = Number.isSafeInteger(limit) && limit > 0 ? limit : MAX_CANDIDATE_SELECTION
  for (const id of Array.isArray(ids) ? ids as unknown[] : []) {
    if (typeof id !== 'string' || !CANDIDATE_ID.test(id) || seen.has(id)) continue
    seen.add(id)
    next.push(id)
    if (next.length >= max) break
  }
  return next
}

// mergeCandidateSelection 只替换已加载页的选择，因此在其他页选中的 id
// 能跨分页与刷新保留（稳定候选 id）。
export function mergeCandidateSelection(selectedIds: unknown, pageIds: unknown, pageCandidates: unknown): string[] {
  const pageSet: Set<unknown> = new Set((Array.isArray(pageCandidates) ? pageCandidates as unknown[] : []).map(candidate => candidate && (candidate as { id?: unknown }).id).filter(id => typeof id === 'string'))
  const offPage = boundCandidateSelection((Array.isArray(selectedIds) ? selectedIds as unknown[] : []).filter(id => !pageSet.has(id)))
  const onPage = boundCandidateSelection((Array.isArray(pageIds) ? pageIds as unknown[] : []).filter(id => pageSet.has(id)), Math.max(1, MAX_CANDIDATE_SELECTION - offPage.length))
  return boundCandidateSelection([...offPage, ...onPage])
}

export function candidateSelectionSummary(selectedIds: unknown, pageCandidates: unknown): { selected: number; onPage: number; offPage: number } {
  const selected = boundCandidateSelection(selectedIds)
  const pageSet: Set<unknown> = new Set((Array.isArray(pageCandidates) ? pageCandidates as unknown[] : []).map(candidate => candidate && (candidate as { id?: unknown }).id).filter(id => typeof id === 'string'))
  const onPage = selected.filter(id => pageSet.has(id)).length
  return { selected: selected.length, onPage, offPage: selected.length - onPage }
}