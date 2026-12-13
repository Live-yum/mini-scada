type NativeClone = (value: unknown) => unknown

function isDocument(value: unknown): value is Record<string, any> {
  return value !== null && typeof value === 'object' && !Array.isArray(value)
}

// Saved/editor snapshots arrive as JSON documents. Keep the original
// immutable snapshot for projection, and fork a live editable copy without
// constructing a second full JSON text just for history.
export function forkEditorDraft(
  source: unknown,
  nativeClone: NativeClone | null = typeof globalThis.structuredClone === 'function' ? value => globalThis.structuredClone(value) : null,
): Record<string, any> | null {
  if (!isDocument(source)) return null
  if (nativeClone) {
    try {
      const draft = nativeClone(source)
      if (draft !== source && isDocument(draft)) return draft
    } catch {
      // A platform without a working native clone keeps the former JSON
      // round trip. This also handles inputs native cloning cannot copy.
    }
  }
  try {
    const draft = JSON.parse(JSON.stringify(source))
    return isDocument(draft) ? draft : null
  } catch {
    return null
  }
}
