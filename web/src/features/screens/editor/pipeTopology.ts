import { directPathGeometry, orthogonalPipePathGeometry, PIPE_WAYPOINT_LIMIT, type PipeWaypoint } from '../../../shared/scene/model/orthogonalPipe'
import { readSceneAnchor, type SceneEdge } from '../../../shared/scene/model/sceneEdge'
import { pipePortPoint, type PipeAnchor } from './pipePorts'

export interface AnchoredPipeWaypoint extends PipeWaypoint { anchor?: PipeAnchor }
type PipeTopology=SceneEdge
type Input = Record<string, unknown>
const record = (value: unknown): Input => value && typeof value === 'object' && !Array.isArray(value) ? value as Input : {}
const coordinate = (value: unknown): value is number => typeof value === 'number' && Number.isFinite(value) && Math.abs(value) <= 100000
const round = (v: number) => Math.round(v * 1000) / 1000 || 0


export function createPipeTopology(input: readonly AnchoredPipeWaypoint[]): PipeTopology | undefined {
 const start = readSceneAnchor(input[0]?.anchor), end = readSceneAnchor(input.at(-1)?.anchor)
 if ((!start && !end) || input.length < 2 || input.length > PIPE_WAYPOINT_LIMIT) return
 return {
  version: 1,
  waypoints: input.map(({ point, verticalFirst }) => ({ point: { x: round(point.x), y: round(point.y) }, verticalFirst })),
  ...(start ? { start } : {}), ...(end ? { end } : {}),
 }
}

function readPipeTopology(value: unknown, id: string): PipeTopology | null {
 const r = record(value)
 if (r.version !== 1 || !Array.isArray(r.waypoints) || r.waypoints.length < 2 || r.waypoints.length > PIPE_WAYPOINT_LIMIT) return null
 const start = readSceneAnchor(r.start), end = readSceneAnchor(r.end)
 if ((!start && !end) || (r.start !== undefined && !start) || (r.end !== undefined && !end) ||
     start?.objectId === id || end?.objectId === id) return null
 const waypoints: PipeWaypoint[] = []
 for (const input of r.waypoints) {
  const waypoint = record(input), point = record(waypoint.point)
  if (!coordinate(point.x) || !coordinate(point.y) || typeof waypoint.verticalFirst !== 'boolean') return null
  waypoints.push({ point: { x: round(point.x), y: round(point.y) }, verticalFirst: waypoint.verticalFirst })
 }
 return { version: 1, waypoints, start, end, ...(r.routing==='direct'?{routing:'direct' as const}:{}) }
}

// Stable index over object membership and attachment references only. A device
// transform is deliberately not a dependency, so ordinary moves reuse it.
export function indexPipeTopology(objects: readonly Input[]) {
 const byDevice = new Map<string, Set<string>>()
 const pipes = new Map<string, PipeTopology>()
 for (const object of objects) {
  if (object.type !== 'polyline' || !object.pipeTopology || object.parentId || typeof object.id !== 'string') continue
  const topology = readPipeTopology(object.pipeTopology, object.id)
  if (!topology) continue
  pipes.set(object.id, topology)
  for (const anchor of [topology.start, topology.end]) {
   if (!anchor) continue
   const set = byDevice.get(anchor.objectId) ?? new Set<string>()
   set.add(object.id)
   byDevice.set(anchor.objectId, set)
  }
 }
 return { byDevice, pipes }
}

export function pipeRenderingChanged(before: Input, after: Input) {
 return JSON.stringify(before.transform) !== JSON.stringify(after.transform) ||
        JSON.stringify(before.geometry) !== JSON.stringify(after.geometry) || before.parentId !== after.parentId
}

// The last committed endpoint position is also the free endpoint after its
// device is deleted/reparented. Preserve intermediate positions and bend choices.
// Invalid/collapsed routes retain the previous drawable polyline until the
// geometry can be resolved again; no stale reference is silently substituted.
export function reconcilePipe(topology: PipeTopology, getObject: (id: string) => unknown, locatePort=pipePortPoint) {
 const waypoints = topology.waypoints.slice()
 const next = { ...topology, waypoints }
 let changed = false
 for (const [key, index] of [['start', 0], ['end', waypoints.length - 1]] as const) {
  const anchor = next[key]
  if (!anchor) continue
  const point = locatePort(getObject(anchor.objectId), anchor.side)
  if (!point) { delete next[key]; changed = true; continue }
  const p = { x: round(point.x), y: round(point.y) }
  const previous = waypoints[index]
  if (p.x !== previous.point.x || p.y !== previous.point.y) {
   changed = true
   waypoints[index] = { ...previous, point: p }
  }
 }
 if (!changed) return null
 const distinct = waypoints.filter((waypoint,i) => {
  const previous = waypoints[i - 1]?.point
  return !previous || previous.x !== waypoint.point.x || previous.y !== waypoint.point.y
 })
 const path = topology.routing==='direct'?directPathGeometry(distinct.map(w=>w.point)):orthogonalPipePathGeometry(distinct)
 // A collapsed route retains its last drawable geometry and waypoint positions.
 // Still remove dead anchors, even if the other device temporarily collapsed it.
 if (!path) next.waypoints = topology.waypoints
 return { path, topology: next.start || next.end ? next : undefined }
}
