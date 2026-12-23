// Leafer 2.3.5 Run.end clears values, but leaves both numeric properties
// allocated forever. Keep its clock, diagnostics and nested timers intact.
// Recheck this adapter when upgrading Leafer.
type Timer = Pick<typeof import('leafer-ui').Run, 'idMap' | 'nameMap' | 'end'>
const installed = new WeakSet<Timer>()

export function releaseFinishedTimings(run: Timer | undefined) {
  if (!run || installed.has(run)) return
  const end = run.end
  run.end = function (id, microsecond) {
    try {
      return end.call(this, id, microsecond)
    } finally {
      delete run.idMap[id]
      delete run.nameMap[id]
    }
  }
  installed.add(run)
}
