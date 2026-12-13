// 全局“配置时区”状态：界面所有时间输入/显示都从这里读取 IANA 时区名。
// 唯一来源是服务端设置（GET /settings 的 data.system.settings.timezone）；没有读到
// 或读到非法值时回退到与服务端默认值一致的 UTC（internal/transport/settings.go）。
// 保存设置成功后由 systemSettingsState 直接写入，已打开页面无需刷新即可重新渲染；
// 登录/启动时由 App.vue、运行时入口 main.ts 拉取一次。
import { computed, readonly, ref } from 'vue'
import { request } from '../api/client'
import { DEFAULT_TIMEZONE, isValidTimeZone, normalizeTimeZone, zoneLabel } from './time'

interface SettingsTimezoneResponse {
  system?: { settings?: { timezone?: string } }
}

const timeZoneState = ref(DEFAULT_TIMEZONE)

// 只读导出：避免任何页面在本地“猜”一个时区覆盖服务端配置。
export const configuredTimeZone = readonly(timeZoneState)
export const timeZoneLabel = computed(() => zoneLabel(timeZoneState.value))
export const timeZoneLoaded = ref(false)
export const timeZoneError = ref('')

// 保存设置成功后调用：服务端已校验，这里再规范化一次，非法值不覆盖当前时区。
export function setConfiguredTimeZone(value: unknown): string {
  if (!isValidTimeZone(value)) return timeZoneState.value
  timeZoneState.value = value
  timeZoneLoaded.value = true
  timeZoneError.value = ''
  return value
}

// Apply a zone delivered by an authorized server response (view token exchange
// or the X-System-Timezone header on runtime responses). Invalid values must
// never overwrite the current zone: callers use the boolean to show an explicit
// fallback instead of pretending the configuration was loaded.
export function applyServerTimeZone(value: unknown): boolean {
  if (!isValidTimeZone(value)) return false
  timeZoneState.value = normalizeTimeZone(value)
  timeZoneLoaded.value = true
  timeZoneError.value = ''
  return true
}

// Mark the configured zone as unavailable. The UI keeps displaying UTC but gets
// a non-empty error so it can say so instead of presenting the fallback as the
// real configuration.
export function reportTimeZoneUnavailable(message: string): void {
  timeZoneState.value = DEFAULT_TIMEZONE
  timeZoneLoaded.value = false
  timeZoneError.value = message
}

let inflight: Promise<string> | null = null

// 从 GET /settings 读取当前配置时区。失败不抛错：页面继续用 UTC 显示，
// 由设置页的正常错误提示负责暴露服务端问题。并发调用共享同一次请求。
export async function loadConfiguredTimeZone(force = false): Promise<string> {
  if (inflight) return inflight
  if (timeZoneLoaded.value && !force) return timeZoneState.value
  // Assign the shared promise only after it exists, and clear it in the caller:
  // if the request helper throws synchronously the IIFE settles before the
  // assignment, and an inner finally would leave a stale resolved inflight
  // promise that turns every later forced reload into a no-op.
  const pending = (async () => {
    try {
      const data = await request<SettingsTimezoneResponse>('/settings', 'GET')
      const zone = data?.system?.settings?.timezone
      if (!applyServerTimeZone(zone)) throw new Error('服务端时区配置无效')
      return timeZoneState.value
    } catch (error) {
      timeZoneError.value = error instanceof Error ? error.message : '读取时区配置失败'
      return timeZoneState.value
    }
  })()
  inflight = pending
  try {
    return await pending
  } finally {
    if (inflight === pending) inflight = null
  }
}

export function useConfiguredTimeZone() {
  return { timeZone: configuredTimeZone, label: timeZoneLabel, loaded: timeZoneLoaded, error: timeZoneError, load: loadConfiguredTimeZone, set: setConfiguredTimeZone }
}