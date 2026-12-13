export interface MultiHistorySample { timeMs: number; value: null | boolean | number | string; quality: string }
export interface MultiHistoryPoint { id: string; code: string; name: string; type: string; unit: string }
export interface MultiHistorySeries { point: MultiHistoryPoint; samples: MultiHistorySample[]; truncated: boolean }
export interface MultiHistoryResult { versionId: string; startMs: number; endMs: number; points: MultiHistorySeries[] }

const ID = /^[0-9a-f]{32}$/
const TYPES = new Set(["bool", "int32", "int64", "float32", "float64", "text"])
const QUALITIES = new Set(["good", "bad", "uncertain", "stale", "unknown"])
const WINDOW_MS = 3600000
const MAX_POINTS = 5
const MAX_SAMPLES = 200

function fail(message: string): never { throw new Error(message) }
function text(value: unknown, max: number): boolean { return typeof value === "string" && value.length > 0 && value.length <= max }

/** Number.isSafeInteger 的类型守卫版本：运行时行为与直接调用完全一致。 */
function safeInteger(value: unknown): value is number {
  return Number.isSafeInteger(value)
}

function nullableValue(value: unknown): boolean {
  if (value === null) return true
  if (typeof value === "boolean") return true
  if (typeof value === "number") return Number.isFinite(value)
  if (typeof value === "string") return value.length <= 4096
  return false
}

// normalizeMultiHistory 校验对象级多点历史载荷并按原引用返回；组件不渲染未校验样本。
export function normalizeMultiHistory(value: unknown, expectedVersion: string): MultiHistoryResult {
  if (!value || typeof value !== "object" || Array.isArray(value)) fail("多点历史响应无效")
  const result = value as { versionId?: unknown; startMs?: unknown; endMs?: unknown; points?: unknown }
  if (result.versionId !== expectedVersion) fail("多点历史版本不匹配")
  if (!safeInteger(result.startMs) || !safeInteger(result.endMs) || result.endMs - result.startMs !== WINDOW_MS) fail("多点历史时间窗口无效")
  if (!Array.isArray(result.points) || result.points.length < 1 || result.points.length > MAX_POINTS) fail("多点历史测点数量无效")
  const seen = new Set<string>()
  for (const rawSeries of result.points as unknown[]) {
    if (!rawSeries || typeof rawSeries !== "object" || Array.isArray(rawSeries)) fail("多点历史序列无效")
    const series = rawSeries as { point?: unknown; samples?: unknown; truncated?: unknown }
    const point = series.point as { id?: unknown; code?: unknown; name?: unknown; type?: unknown; unit?: unknown } | null
    if (!point || typeof point !== "object" || !ID.test(point.id as string) || seen.has(point.id as string)) fail("多点历史测点标识无效")
    seen.add(point.id as string)
    if (!text(point.code, 120) || !text(point.name, 200) || !TYPES.has(point.type as string) || typeof point.unit !== "string" || point.unit.length > 32) fail("多点历史测点元数据无效")
    const samples = series.samples
    if (!Array.isArray(samples) || samples.length > MAX_SAMPLES) fail("多点历史样本数量无效")
    if (typeof series.truncated !== "boolean" || (series.truncated && samples.length !== MAX_SAMPLES)) fail("多点历史截断标记无效")
    let previous = result.startMs - 1
    for (const rawSample of samples as unknown[]) {
      const sample = rawSample as { timeMs?: unknown; quality?: unknown; value?: unknown }
      if (!sample || typeof sample !== "object" || Array.isArray(sample) || !safeInteger(sample.timeMs) || sample.timeMs < result.startMs || sample.timeMs >= result.endMs || sample.timeMs <= previous) fail("多点历史样本时间无效")
      previous = sample.timeMs
      if (!QUALITIES.has(sample.quality as string) || !nullableValue(sample.value)) fail("多点历史样本值无效")
    }
  }
  return value as MultiHistoryResult
}
