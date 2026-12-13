// Shared domain types for the screen manager page. Moved out of Screens.vue so
// child components and the composition modules can share the same shapes
// without importing the page (no barrel, no cycles).

export interface Screen {
  id: string
  name: string
  slug: string
  mode: string
  version: number
  draftVersionId: string
  publishedVersionId: string
  folderId?: string
}

export type EditorBlueprint = Pick<Screen, 'id' | 'name' | 'folderId' | 'draftVersionId'>

export interface Folder {
  id: string
  parentId?: string
  name: string
  version: number
  createdMs: number
}

export interface MgpCapability {
  engine?: string
  engineError?: string
  isolation?: string
  converterVersion?: string
  fonts?: unknown[]
  embeddedFont?: { available?: boolean; license?: string }
  issues?: string[]
}

export interface ImportResult {
  scene: unknown
  diagnostics: Array<{ severity: string; code: string; message: string }>
  objectCount: number
}

export interface ImportedScreen {
  path: string
  result: ImportResult
}

export type StageConflict = 'fail' | 'skip' | 'rename' | 'overwrite'

export interface StageScreen {
  id: string
  sourcePath: string
  name: string
  objectCount: number
  diagnostics: unknown[]
  scene?: unknown
  slug: string
  include: boolean
  conflict: StageConflict
}

export interface Stage {
  id: string
  version: number
  screens: StageScreen[]
  diagnostics: unknown[]
  status?: string
  needsConfirmation?: boolean
  converterVersion?: string
  engine?: string
  isolation?: string
  candidateCount?: number
  candidateIssueCount?: number
}

export interface PendingBatch {
  id: string
  kind: string
  createdMs: number
}

export interface MultiStageResult {
  file: string
  id?: string
  screens?: number
  error?: string
}

export interface ScreenCommitResult {
  id: string
  name: string
  slug: string
  status: string
  message?: string
  screenId?: string
  versionId?: string
}

export interface RestoredVersion {
  screenId: string
  versionId: string
  screenVersion: number
}

export interface EditorDoc {
  id: string
  name: string
  scene: unknown
  text: string | null
  savedScene: unknown
  jsonDirty: boolean
  dirty: boolean
  version: number
  draftVersionId: string
  publishedVersionId: string
  stale: boolean
}

export interface ViewToken {
  id: string
  createdMs: number
  expiresMs?: number
  revoked: boolean
}

export interface CandidateOption {
  id: string
  x: number | null
  y: number | null
}

export interface DraftSceneResponse {
  scene: unknown
  versionId: string
  screenVersion: number
}
