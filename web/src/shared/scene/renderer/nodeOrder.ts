// Return the keys whose relative order can be retained. The longest increasing
// subsequence avoids reparenting neighbours of a moved object or layer.
export function stableKeys(previous: readonly string[], desired: readonly string[]): Set<string> {
  const index = new Map(previous.map((key, i) => [key, i]))
  const tails: number[] = []
  const ends: number[] = []
  const predecessor: number[] = []
  for (let i = 0; i < desired.length; i++) {
    const rank = index.get(desired[i])
    if (rank === undefined) continue
    let low = 0, high = tails.length
    while (low < high) {
      const mid = (low + high) >>> 1
      if (tails[mid] < rank) low = mid + 1
      else high = mid
    }
    predecessor[i] = low ? ends[low - 1] : -1
    tails[low] = rank
    ends[low] = i
  }
  const stable = new Set<string>()
  for (let i = ends[ends.length - 1]; i >= 0; i = predecessor[i]) stable.add(desired[i])
  return stable
}

// Removed keys have already been disposed. New keys are initially detached.
// A single logical shape may own several adjacent children (e.g. a level gauge).
export function syncNodeOrder<T>(
  target: { add(item: T): void; remove(item: T): void; addAt?(item: T, index: number): void },
  previous: readonly string[], desired: readonly string[], children: (id: string) => T[],
) {
  if (previous.length === desired.length && previous.every((id,i) => desired[i] === id)) return
  const keep = target.addAt ? stableKeys(previous, desired) : new Set<string>()
  if (!target.addAt) {
    for (let i = 0; i < previous.length && previous[i] === desired[i]; i++) keep.add(previous[i])
  }
  for (const id of previous) if (!keep.has(id)) {
    for (const child of children(id)) target.remove(child)
  }
  let index = 0, remaining = keep.size
  for (const id of desired) {
    const group = children(id)
    if (keep.has(id)) { index += group.length; remaining--; continue }
    for (const child of group) {
      if (remaining && target.addAt) target.addAt(child, index)
      else target.add(child)
      index++
    }
  }
}
