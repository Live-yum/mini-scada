// Shared screen-manager context provided by Screens.vue and injected by the
// presentational panels. Keeping the refs in one object avoids prop drilling
// while the page still owns fetching, routing and the editor draft state.
import type { InjectionKey, Ref } from 'vue'
import type { Folder, PendingBatch, Screen } from './types'
import type { ScreensStage } from './useScreensStage'

export interface ScreensContext {
  screens: Ref<Screen[]>
  folders: Ref<Folder[]>
  selected: Ref<Screen | null>
  pending: Ref<PendingBatch[]>
  busy: Ref<boolean>
  error: Ref<string>
  notice: Ref<string>
  execute: (fn: () => Promise<void>) => Promise<void>
  loadScreens: () => Promise<void>
  loadFolders: () => Promise<void>
  flow: ScreensStage
}

export const screensContextKey: InjectionKey<ScreensContext> = Symbol('screens-context')
