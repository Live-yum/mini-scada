import { computed, onBeforeUnmount, ref, shallowRef, watch, type Ref } from 'vue'
import { request } from '../../shared/api/client'
import { normalizeScreenPage, screenListQuery, type ScreenPageData } from './screensList'

export interface ScreenManagerPageInput {
  active: () => boolean
  search: Ref<string>
  folderId: Ref<string>
  publication: Ref<string>
  page: Ref<number>
  pageSize: Ref<number>
}

// Card/table management uses one bounded page; editor discovery and legacy
// callers retain their separate catalog contract.
export function useScreenManagerPage(input: ScreenManagerPageInput) {
  const data = shallowRef<ScreenPageData>(normalizeScreenPage(null))
  const pending = ref(false)
  const error = ref('')
  const query = computed(() => input.active() ? screenListQuery({
    search: input.search.value, folderId: input.folderId.value, publication: input.publication.value,
    page: input.page.value, pageSize: input.pageSize.value,
  }) : '')
  const current = shallowRef('')
  let controller: AbortController | undefined
  let timer: ReturnType<typeof setTimeout> | undefined

  function cancel() {
    if (timer !== undefined) { clearTimeout(timer); timer = undefined }
    controller?.abort()
    controller = undefined
  }
  async function refresh(expectedQuery = query.value): Promise<void> {
    if (!expectedQuery || expectedQuery !== query.value) return
    cancel()
    const task = new AbortController()
    controller = task
    pending.value = true
    error.value = ''
    current.value = ''
    try {
      const page = normalizeScreenPage(await request<unknown>(expectedQuery, 'GET', undefined, task.signal))
      if (task.signal.aborted || expectedQuery !== query.value) return
      data.value = page
      const lastPage = Math.max(1, Math.ceil(page.total / page.pageSize))
      if (input.page.value > lastPage) {
        input.page.value = lastPage
        return
      }
      current.value = expectedQuery
    } catch (e) {
      if (task.signal.aborted || expectedQuery !== query.value) return
      error.value = e instanceof Error ? e.message : '读取画面列表失败'
    } finally {
      if (controller === task) {
        controller = undefined
        if (expectedQuery === query.value) pending.value = false
      }
    }
  }
  watch(query, (next, previous) => {
    cancel()
    if (!next) { pending.value = false; return }
    pending.value = true
    error.value = ''
    // Only typing is debounced. Paging, folder and publication changes pass
    // through immediately; abandoned requests can't update rows or total.
    const term = (s: string) => new URL(s, 'http://localhost').searchParams.get('search')
    if (previous && term(previous) !== term(next)) {
      timer = setTimeout(() => void refresh(next), 180)
    } else void refresh(next)
  }, { immediate: true })
  onBeforeUnmount(cancel)

  return {
    rows: computed(() => current.value === query.value && !!current.value ? data.value.items : []),
    total: computed(() => data.value.total),
    pending, error, refresh,
  }
}
