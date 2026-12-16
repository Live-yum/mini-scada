export interface Connection { id: string; name: string; protocol: string; enabled: boolean; state?: string; description: string; version: number }
export interface Point { id: string; connectionId: string; code: string; name: string; type: string; unit: string; enabled: boolean; version: number; archived?:boolean; deviceLabel?: string }
// 设备标签聚合视图：设备不是独立实体，而是按测点 device_label 聚合出的只读行。
export interface DeviceLabel { label: string; count: number; connectionCount: number; lastUpdatedMs: number }
export interface Sample { pointId: string; value: string | number | boolean | null; quality: string; source?: string; receivedTime?: string; lastGoodTime?:string; rawQuality?:string }
export interface Page<T> { items: T[]; total: number; page: number; pageSize: number }
export interface OverviewProtocolCount { protocol: string; count: number }
export interface OverviewConnectionSummary { total:number; enabled:number; disabled:number; connected:number; connecting:number; abnormal:number; unknown:number; idle?:number; scanned:number; truncated:boolean; partial:boolean; byProtocol: OverviewProtocolCount[] }
export interface OverviewAttentionItem { id:string; name:string; protocol:string; description:string; state:string }
export interface OverviewHistory { status:string; checkedAt:number; detail?:string }
export interface Overview { connections: number; points: number; historian: string; historyQueued: number; historyQueuedBytes:number; historyOldestMs:number; historyDropped:number; historyEventOverflow:number; historyEventWriteFailed:number; historyMemoryQueued:number; historyMemoryCapacity:number; collector: string; generatedAt?:number; history?: OverviewHistory; connectionSummary?: OverviewConnectionSummary; attention?: { items: OverviewAttentionItem[]; total:number; truncated:boolean }; warnings?: string[]; historyQueueKnown?: boolean }
let csrf = ''
export function setCsrf(value: string) { csrf = value }
export class ApiError extends Error {
  code: string
  details: unknown
  status: number
  constructor(message: string, code: string, details: unknown, status: number) { super(message); this.name = 'ApiError'; this.code = code; this.details = details; this.status = status }
}
function apiError(result: { error?: { message?: string; code?: string; details?: unknown } }, status: number) { return new ApiError(result.error?.message || `请求失败 (${status})`, result.error?.code || '', result.error?.details || null, status) }
export async function download(path:string, body:unknown, signal?:AbortSignal):Promise<Blob> {
  const response=await fetch(`/api/v1${path}`,{method:'POST',headers:{'X-CSRF-Token':csrf,'Content-Type':'application/json'},body:JSON.stringify(body),...(signal ? {signal} : {})})
  if(!response.ok){const result=await response.json();throw new Error(result.error?.message||`请求失败 (${response.status})`)}
  return response.blob()
}
export async function upload<T>(path:string, body:FormData, signal?:AbortSignal):Promise<T> {
  const response=await fetch(`/api/v1${path}`,{method:'POST',headers:{'X-CSRF-Token':csrf},body,...(signal ? {signal} : {})})
  let result: {data?: T; error?: {message?: string}}
  try { result=await response.json() } catch { throw new Error(`服务返回无效响应 (${response.status})`) }
  if(!response.ok) throw new Error(result.error?.message || `请求失败 (${response.status})`)
  return result.data as T
}
export async function request<T>(path: string, method = 'GET', body?: unknown, signal?: AbortSignal, encoding?:'encoded-json'): Promise<T> {
  const response = await fetch(`/api/v1${path}`, { method, headers: { ...(body !== undefined ? { 'Content-Type': 'application/json' } : {}), ...(csrf ? { 'X-CSRF-Token': csrf } : {}) }, ...(body !== undefined ? { body: encoding==='encoded-json' ? body as Blob : JSON.stringify(body) } : {}), ...(signal ? { signal } : {}) })
  let result: { data?: T; error?: { message?: string; code?: string; details?: unknown } }
  try { result = await response.json() } catch { throw new Error(`服务返回无效响应 (${response.status})`) }
  if (!response.ok) throw apiError(result, response.status)
  return result.data as T
}
