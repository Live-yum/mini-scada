// 系统管理分页的共享状态：只调用既有 API（GET/PATCH /settings、POST /settings/test），
// 保留原 SystemSettings.vue 的字段、校验、错误与请求语义；页面切换时清理定时器与未完成请求。
import { inject, onMounted, onUnmounted, reactive, ref, type InjectionKey, type Ref } from 'vue'
import { request } from '../../shared/api/client'
import { setConfiguredTimeZone } from '../../shared/time/timeZone'

export const SETTINGS_SECTIONS = ['general', 'historian', 'limits', 'status', 'logs', 'backup', 'security'] as const
export type SettingsSection = (typeof SETTINGS_SECTIONS)[number]

export interface HistoryEventQueue {
  queued: number
  capacity: number
  sessionOverflow: number
  sessionStale: number
  sessionReordered: number
  sessionWriteFailed: number
}
export interface HistoryWriteFailure { at: string; category: string }
export interface HistoryStatus {
  status: string
  queueRows: number
  queueBytes: number
  oldestQueuedAt: string | null
  droppedFull: number
  persistedOverflow: number
  persistedStale: number
  persistedReordered: number
  persistedWriteFailed: number
  eventQueue?: HistoryEventQueue
  lastWriteFailure?: HistoryWriteFailure
}
export interface DiskStatus { status: string; availableBytes?: number; totalBytes?: number; usedPercent?: number }
export interface TTLStatus {
  status: string
  targetPath?: string
  targetFound?: boolean
  targetTTLms?: number
  expectedTTLms?: number
  ruleCount?: number
  rules?: unknown[]
}
export interface MQTTDiagnostics { rateDropped: number; pointsOverLimit: number }
export interface AssetGCStatus {
  at?: string
  status: string
  files: number
  referenced: number
  candidates: number
  candidateBytes?: number
  deleted: number
  deletedBytes: number
  missingReferenced: number
  skipped: number
}
export interface OriginalsGCStatus {
  at?: string
  status: string
  files: number
  referenced: number
  candidates: number
  candidateBytes?: number
  deleted: number
  deletedBytes: number
  missing: number
  skipped: number
}
export interface IoTDBSettings { host: string; port: number; username: string; hasPassword: boolean }
export interface IoTDBRuntime {
  configured: boolean
  source: string
  host?: string
  port?: number
  username?: string
  hasPassword?: boolean
}
export interface ImportLimits { maxArchiveMB: number; maxJsonMB: number; maxEntries: number }
export interface SystemSettingsDoc {
  timezone: string
  historyRetentionDays: number
  iotdb?: IoTDBSettings
  importLimits?: ImportLimits
}
export interface MGPFontCapability {
  family: string
  style: string
  requested: string
  path: string
  digest: string
  embedded: boolean
  fallback: boolean
  fallbackPath?: string
  fallbackEmbedded: boolean
  exact: boolean
  error?: string
}
export interface MGPEmbeddedFont {
  available: boolean
  path: string
  digest: string
  license: string
  vendor: string
}
export interface MGPWorkerLimits { timeoutMs: number; memoryMb: number }
export interface MGPStatus {
  engine: string
  engineError?: string
  isolation: string
  isolationError?: string
  converterVersion: string
  worker: MGPWorkerLimits
  fonts: MGPFontCapability[]
  embeddedFont: MGPEmbeddedFont
  issues?: string[]
}
export interface SystemStatus {
  history: HistoryStatus
  disk: DiskStatus
  ttl?: TTLStatus | null
  mqtt?: MQTTDiagnostics | null
  iotdb?: IoTDBRuntime
  assetGc?: AssetGCStatus | null
  originalsGc?: OriginalsGCStatus | null
  system?: { settings: SystemSettingsDoc; version: number }
  mgp?: MGPStatus
}
export interface SavedSettings {
  version: number
  timezone: string
  historyRetentionDays: number
  iotdb: IoTDBSettings | null
}
export interface SettingsMessage { error: string; notice: string }
interface SaveSettingsResponse { settings: SystemSettingsDoc; version: number }

export const IMPORT_LIMIT_DEFAULTS: ImportLimits = { maxArchiveMB: 50, maxJsonMB: 16, maxEntries: 10000 }

export interface SettingsState {
  status: Ref<SystemStatus | null>
  loading: Ref<boolean>
  readError: Ref<string>
  updatedAt: Ref<Date | null>
  generalForm: { timezone: string }
  historianForm: { historyRetentionDays: number }
  iotdbForm: { host: string; port: number; username: string; password: string }
  importForm: ImportLimits
  importLimits: Ref<ImportLimits | null>
  saved: Ref<SavedSettings>
  busy: Ref<boolean>
  dependencyBusy: Ref<boolean>
  dependencyStatus: Ref<string>
  messages: Record<SettingsSection, SettingsMessage>
  refresh: () => Promise<void>
  saveTimezone: () => Promise<void>
  saveRetention: () => Promise<void>
  saveIoTDB: () => Promise<void>
  clearIoTDB: () => Promise<void>
  saveImportLimits: () => Promise<void>
  testDependency: () => Promise<void>
  setAutoRefresh: (enabled: boolean) => void
  clearMessage: (scope: SettingsSection) => void
}

export function createSettingsState(options: { autoRefresh?: boolean } = {}): SettingsState {
  const status = ref<SystemStatus | null>(null)
  const loading = ref(false)
  const readError = ref('')
  const updatedAt = ref<Date | null>(null)
  const generalForm = reactive({ timezone: 'UTC' })
  const historianForm = reactive({ historyRetentionDays: 365 })
  const iotdbForm = reactive({ host: '', port: 6667, username: '', password: '' })
  const importForm = reactive<ImportLimits>({ ...IMPORT_LIMIT_DEFAULTS })
  const importLimits = ref<ImportLimits | null>(null)
  const saved = ref<SavedSettings>({ version: 0, timezone: 'UTC', historyRetentionDays: 365, iotdb: null })
  const busy = ref(false)
  const dependencyBusy = ref(false)
  const dependencyStatus = ref('')
  const messages = reactive<Record<SettingsSection, SettingsMessage>>({
    general: { error: '', notice: '' },
    historian: { error: '', notice: '' },
    limits: { error: '', notice: '' },
    status: { error: '', notice: '' },
    logs: { error: '', notice: '' },
    backup: { error: '', notice: '' },
    security: { error: '', notice: '' },
  })
  let active = true
  let auto = false
  let timer: ReturnType<typeof setInterval> | undefined
  let pending: AbortController | undefined

  function clearMessage(scope: SettingsSection) {
    messages[scope].error = ''
    messages[scope].notice = ''
  }
  function setError(scope: SettingsSection, text: string) {
    messages[scope].error = text
    messages[scope].notice = ''
  }
  function setNotice(scope: SettingsSection, text: string) {
    messages[scope].notice = text
    messages[scope].error = ''
  }

  // 从 GET /settings 中同步表单；版本未变化时不覆盖用户正在编辑的内容（与原实现一致）。
  function syncSettings(data: SystemStatus | null) {
    const system = data?.system
    if (!system || typeof system.version !== 'number' || !system.settings) return
    // 配置时区是服务端全局状态：即使版本未变（表单不被覆盖）也同步给全局时区，
    // 让历史/日志等页面在重新读取后立刻使用最新配置。
    setConfiguredTimeZone(system.settings.timezone)
    if (system.version === saved.value.version) return
    // Do not rebase a local edit onto a newer server revision without consent.
    const prior = saved.value
    const limits = importLimits.value ?? IMPORT_LIMIT_DEFAULTS
    if (prior.version && (generalForm.timezone !== prior.timezone ||
        historianForm.historyRetentionDays !== prior.historyRetentionDays ||
        iotdbForm.host !== (prior.iotdb?.host ?? '') || iotdbForm.port !== (prior.iotdb?.port ?? 6667) ||
        iotdbForm.username !== (prior.iotdb?.username ?? '') || iotdbForm.password ||
        importForm.maxArchiveMB !== limits.maxArchiveMB || importForm.maxJsonMB !== limits.maxJsonMB ||
        importForm.maxEntries !== limits.maxEntries)) {
      readError.value = '配置已在其他窗口更新，已保留未提交的输入。请复制修改后刷新页面，再核对新配置。'
      return
    }
    const iotdb = system.settings.iotdb ?? null
    saved.value = {
      version: system.version,
      timezone: system.settings.timezone,
      historyRetentionDays: system.settings.historyRetentionDays,
      iotdb,
    }
    generalForm.timezone = system.settings.timezone
    historianForm.historyRetentionDays = system.settings.historyRetentionDays
    iotdbForm.host = iotdb?.host ?? ''
    iotdbForm.port = iotdb?.port ?? 6667
    iotdbForm.username = iotdb?.username ?? ''
    iotdbForm.password = ''
    importLimits.value = system.settings.importLimits ?? null
    importForm.maxArchiveMB = system.settings.importLimits?.maxArchiveMB ?? IMPORT_LIMIT_DEFAULTS.maxArchiveMB
    importForm.maxJsonMB = system.settings.importLimits?.maxJsonMB ?? IMPORT_LIMIT_DEFAULTS.maxJsonMB
    importForm.maxEntries = system.settings.importLimits?.maxEntries ?? IMPORT_LIMIT_DEFAULTS.maxEntries
  }

  async function refresh(): Promise<void> {
    if (loading.value) return
    loading.value = true
    const controller = new AbortController()
    pending = controller
    const timeout = setTimeout(() => controller.abort(), 10000)
    try {
      const data = await request<SystemStatus>('/settings', 'GET', undefined, controller.signal)
      if (!active) return
      if (!data || typeof data !== 'object' || !data.history || !data.disk) throw Error('系统状态响应无效')
      status.value = data
      readError.value = ''
      syncSettings(data)
      updatedAt.value = new Date()
    } catch (e) {
      if (active) readError.value = controller.signal.aborted ? '读取系统状态超时' : e instanceof Error ? e.message : '读取系统状态失败'
    } finally {
      clearTimeout(timeout)
      if (pending === controller) pending = undefined
      if (active) loading.value = false
    }
  }

  function startAuto() {
    auto = true
    void refresh()
    if (!timer) timer = setInterval(() => { void refresh() }, 15000)
  }
  function stopAuto() {
    auto = false
    if (timer) { clearInterval(timer); timer = undefined }
  }
  function setAutoRefresh(enabled: boolean) {
    if (enabled === auto) return
    if (enabled) startAuto()
    else stopAuto()
  }

  // PATCH /settings 的统一流程：expectedVersion 语义与保存后重新读取保持不变。
  async function patchSettings(
    scope: SettingsSection,
    body: Record<string, unknown>,
    success: string,
    apply: (result: SaveSettingsResponse) => void,
  ): Promise<void> {
    if (busy.value) return
    busy.value = true
    clearMessage(scope)
    // expectedVersion is unconditional on the server, including the very first
    // write (version 0). Sending it every time keeps the API contract honest and
    // turns a concurrent change into an explicit conflict instead of a silent
    // overwrite.
    const payload: Record<string, unknown> = { ...body, expectedVersion: saved.value.version }
    try {
      const result = await request<SaveSettingsResponse>('/settings', 'PATCH', payload)
      if (!result || typeof result.version !== 'number' || result.version < 1 || !result.settings) throw Error('保存响应无效')
      saved.value = { ...saved.value, version: result.version }
      apply(result)
      setNotice(scope, success)
      await refresh()
    } catch (e) {
      setError(scope, e instanceof Error && e.message ? e.message : '保存失败')
      await refresh()
    } finally {
      busy.value = false
    }
  }

  async function saveTimezone(): Promise<void> {
    await patchSettings('general', { timezone: generalForm.timezone }, '时区已保存并立即应用到界面显示与历史查询；历史保留天数只影响系统状态中 TTL 诊断的比较基准，不会自动修改 IoTDB TTL。', result => {
      generalForm.timezone = result.settings.timezone
      saved.value = { ...saved.value, timezone: result.settings.timezone }
      // 保存成功后立即切换全局时区：已打开页面的时间输入/显示随之更新，无需刷新。
      setConfiguredTimeZone(result.settings.timezone)
    })
  }

  async function saveRetention(): Promise<void> {
    await patchSettings('historian', { historyRetentionDays: historianForm.historyRetentionDays }, '历史保留天数已保存；它只影响系统状态中 TTL 诊断的比较基准，不会自动修改 IoTDB TTL。', result => {
      saved.value = { ...saved.value, historyRetentionDays: result.settings.historyRetentionDays }
      historianForm.historyRetentionDays = result.settings.historyRetentionDays
    })
  }

  async function saveIoTDB(): Promise<void> {
    const body: Record<string, unknown> = {
      iotdb: { host: iotdbForm.host.trim(), port: iotdbForm.port, username: iotdbForm.username.trim() },
    }
    if (iotdbForm.password) (body.iotdb as Record<string, unknown>).password = iotdbForm.password
    await patchSettings('historian', body, 'IoTDB 连接已保存并已应用到历史写入与查询。', result => {
      const iotdb = result.settings.iotdb ?? null
      saved.value = { ...saved.value, iotdb }
      iotdbForm.host = iotdb?.host ?? ''
      iotdbForm.port = iotdb?.port ?? 6667
      iotdbForm.username = iotdb?.username ?? ''
      iotdbForm.password = ''
    })
  }

  async function clearIoTDB(): Promise<void> {
    if (busy.value || !saved.value.iotdb) return
    if (!confirm('清除已保存的 IoTDB 连接？重启后将改为使用环境变量。')) return
    await patchSettings('historian', { iotdb: { host: '', port: 0, username: '' } }, '已清除保存的 IoTDB 连接；重启后使用环境变量配置。', result => {
      saved.value = { ...saved.value, iotdb: result.settings.iotdb ?? null }
      iotdbForm.host = ''
      iotdbForm.port = 6667
      iotdbForm.username = ''
      iotdbForm.password = ''
    })
  }

  async function saveImportLimits(): Promise<void> {
    await patchSettings('limits', {
      importLimits: { maxArchiveMB: importForm.maxArchiveMB, maxJsonMB: importForm.maxJsonMB, maxEntries: importForm.maxEntries },
    }, '导入限制已保存并立即对新的导入请求生效（上限不会超过内置安全上限）。', result => {
      const limits = result.settings.importLimits ?? null
      importLimits.value = limits
      importForm.maxArchiveMB = limits?.maxArchiveMB ?? IMPORT_LIMIT_DEFAULTS.maxArchiveMB
      importForm.maxJsonMB = limits?.maxJsonMB ?? IMPORT_LIMIT_DEFAULTS.maxJsonMB
      importForm.maxEntries = limits?.maxEntries ?? IMPORT_LIMIT_DEFAULTS.maxEntries
    })
  }

  async function testDependency(): Promise<void> {
    if (dependencyBusy.value) return
    dependencyBusy.value = true
    dependencyStatus.value = ''
    try {
      const result = await request<{ kind: string; status: string }>('/settings/test', 'POST', { kind: 'iotdb' })
      dependencyStatus.value = result?.status === 'available' ? '历史数据库可用' : '历史数据库不可用'
    } catch (e) {
      dependencyStatus.value = e instanceof Error ? e.message : '探测失败'
    } finally {
      dependencyBusy.value = false
    }
  }

  onMounted(() => {
    if (options.autoRefresh) startAuto()
  })
  onUnmounted(() => {
    active = false
    stopAuto()
    pending?.abort()
    pending = undefined
  })

  return {
    status,
    loading,
    readError,
    updatedAt,
    generalForm,
    historianForm,
    iotdbForm,
    importForm,
    importLimits,
    saved,
    busy,
    dependencyBusy,
    dependencyStatus,
    messages,
    refresh,
    saveTimezone,
    saveRetention,
    saveIoTDB,
    clearIoTDB,
    saveImportLimits,
    testDependency,
    setAutoRefresh,
    clearMessage,
  }
}

export const settingsStateKey: InjectionKey<SettingsState> = Symbol('mini-scada-settings-state')

export function useSettingsState(): SettingsState {
  const state = inject(settingsStateKey)
  if (!state) throw new Error('系统设置状态未提供')
  return state
}