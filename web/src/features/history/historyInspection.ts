import type { HistorySample } from './historyQuery'

type SeriesInspection = { code: string; unit: string; samples: readonly HistorySample[] }
type PointerItem = { seriesId?: unknown; value?: unknown }

export function inspectionSeries(code: string, unit: string, rows: readonly HistorySample[]): SeriesInspection {
  return { code, unit, samples: rows }
}

export function crosshair(line: string, background: string, ink: string) {
  return {
    type: 'cross' as const,
    crossStyle: { color: line, width: 1, type: 'dashed' as const },
    lineStyle: { color: line, width: 1 },
    label: { backgroundColor: background, color: ink, borderColor: line, borderWidth: 1 },
  }
}

// Both normalized histories and live receipt buffers are ordered. Look up
// exact timestamps only on hover without copying samples or adding watchers.
function exactSample(rows: readonly HistorySample[], time: number) {
  let low=0, high=rows.length-1
  while(low<=high){
    const mid=low+((high-low)>>1)
    const row=rows[mid]
    if(row.timeMs===time)return row
    if(row.timeMs<time)low=mid+1
    else high=mid-1
  }
}

function html(value: unknown) {
  return String(value).replace(/[&<>"']/g, char => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[char]!))
}

// ECharts can return nearest samples from independently timed series. Each
// tooltip row uses its own real timestamp; never infer simultaneity from the
// axis cursor, or treat a synthetic aggregate-gap row as a real reading.
export function inspectionHTML(
  raw: unknown,
  series: ReadonlyMap<string, SeriesInspection>,
  formatTime: (ms: number) => string,
  qualityLabel: (quality: string) => string,
) {
  const rows = Array.isArray(raw) ? raw as PointerItem[] : [raw as PointerItem]
  return rows.flatMap(point => {
    if (!point || typeof point.seriesId !== 'string' || !Array.isArray(point.value)) return []
    const own = series.get(point.seriesId)
    const [ms, plotted] = point.value
    if (!own || typeof ms !== 'number' || !Number.isFinite(ms)) return []
    const sample = exactSample(own.samples,ms)
    if (!sample) return [`<strong>${html(own.code)}</strong> · ${html(formatTime(ms))} · 无样本`]
    const readable = plotted === null || plotted === undefined || sample.value == null ? '—' : html(sample.value)
    const unit = own.unit && readable !== '—' ? ' ' + html(own.unit) : ''
    return [`<strong>${html(own.code)}</strong> · ${html(formatTime(ms))} · ${readable}${unit} · ${html(qualityLabel(sample.quality))}`]
  }).join('<br/>')
}
