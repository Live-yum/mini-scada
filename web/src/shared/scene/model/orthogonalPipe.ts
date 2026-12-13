// Pure V1 polyline geometry. The editor preview and committed path use the
// same route, and neither introduces device anchors or protocol semantics.
const COORDINATE_LIMIT = 100000
export interface PipePoint { x: number; y: number }
export interface PipeWaypoint { point: PipePoint; verticalFirst: boolean }
export const PIPE_WAYPOINT_LIMIT = 128

function normalize(point: PipePoint): PipePoint | null {
  const valid = (value: number) => Number.isFinite(value) && Math.abs(value) <= COORDINATE_LIMIT
  if (!valid(point.x) || !valid(point.y)) return null
  const rounded = (value: number) => Math.round(value * 1000) / 1000 || 0
  return { x: rounded(point.x), y: rounded(point.y) }
}

export function orthogonalPipeRoute(start: PipePoint, end: PipePoint, verticalFirst: boolean): PipePoint[] | null {
  const a = normalize(start), b = normalize(end)
  if (!a || !b || (a.x === b.x && a.y === b.y)) return null
  if (a.x === b.x || a.y === b.y) return [a, b]
  return [a, verticalFirst ? { x: a.x, y: b.y } : { x: b.x, y: a.y }, b]
}

// Each waypoint records its incoming bend. Joining legs drops only their
// duplicate shared endpoint; an intentional reversal or revisit stays intact.
export function orthogonalPipePath(waypoints: readonly PipeWaypoint[]): PipePoint[] | null {
  if (waypoints.length < 2 || waypoints.length > PIPE_WAYPOINT_LIMIT) return null
  const path: PipePoint[] = []
  for (let i = 1; i < waypoints.length; i++) {
    const leg = orthogonalPipeRoute(waypoints[i - 1].point, waypoints[i].point, waypoints[i].verticalFirst)
    if (!leg) return null
    if (i === 1) path.push(leg[0])
    path.push(...leg.slice(1))
  }
  return path
}

export function orthogonalPipePathGeometry(waypoints: readonly PipeWaypoint[]) {
  const route = orthogonalPipePath(waypoints)
  return route && directPathGeometry(route)
}

export function directPathGeometry(route: readonly PipePoint[]) {
  if(route.length<2||route.length>PIPE_WAYPOINT_LIMIT*2||
    route.some(p=>![p.x,p.y].every(v=>Number.isFinite(v)&&Math.abs(v)<=COORDINATE_LIMIT)))return null
  if(route.every(p=>p.x===route[0].x&&p.y===route[0].y))return null
  const x = Math.min(...route.map(point => point.x)), y = Math.min(...route.map(point => point.y))
  const rounded = (value: number) => Math.round(value * 1000) / 1000
  const points = route.map(point => ({ x: rounded(point.x - x), y: rounded(point.y - y) }))
  const width = Math.max(1, ...points.map(point => point.x))
  const height = Math.max(1, ...points.map(point => point.y))
  if (width > COORDINATE_LIMIT || height > COORDINATE_LIMIT) return null
  return { transform: [1, 0, 0, 1, x, y], geometry: { width, height, points } }
}

export function orthogonalPipeGeometry(start: PipePoint, end: PipePoint, verticalFirst: boolean) {
  return orthogonalPipePathGeometry([{ point: start, verticalFirst: false }, { point: end, verticalFirst }])
}
