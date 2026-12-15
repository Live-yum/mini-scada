// These custom Vue renderers run without a browser. v-model starts by asking
// its host node for the Document/ShadowRoot containing the active element.
// Scope the two minimal constructors to just the files with such a renderer.
export function installMockRendererRoot() {
  const added = []
  for (const key of ['Document', 'ShadowRoot']) {
    if (typeof globalThis[key] === 'undefined') {
      Object.defineProperty(globalThis, key, {value: class {}, configurable: true})
      added.push(key)
    }
  }
  return () => { for (const key of added) delete globalThis[key] }
}

export function mockRendererRoot() {
  const doc = globalThis.document
  if (doc instanceof globalThis.Document) return doc
  return Object.assign(Object.create(globalThis.Document.prototype), {
    activeElement: doc?.activeElement ?? null,
  })
}
