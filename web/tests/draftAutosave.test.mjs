import { test, vi } from 'vitest'
import assert from 'node:assert/strict'
import { effectScope, nextTick, ref } from 'vue'
import { createScreensEditorContext } from '../src/features/screens/screensEditorContext'
import { DRAFT_AUTOSAVE_DELAY_MS, useScreenDraft } from '../src/features/screens/useScreenDraft'

const app = vi.hoisted(() => ({request: vi.fn()}))
vi.mock('../src/shared/api/client', () => ({request: app.request}))

const screen = (id, version = 1) => ({
  id, name:id, slug:id, mode:'editable', version, draftVersionId:'old-'+id, publishedVersionId:'',
})
const scene = n => ({objects:[{id:'a',text:String(n)}]})
function setup() {
  vi.useFakeTimers()
  app.request.mockReset()
  const scope = effectScope()
  const enabled = ref(true)
  const {ctx,draft} = scope.run(()=>{
    const ctx = createScreensEditorContext()
    return {ctx, draft:useScreenDraft({ctx,autoSaveEnabled:()=>enabled.value})}
  })
  app.request.mockImplementation(async (url, method, body) => {
    if(method==='PUT')return {versionId:'new-'+ctx.selected.value.id}
    const current=ctx.selected.value
    return {...screen(current.id,current.version+1),draftVersionId:'new-'+current.id}
  })
  const advance = async time => { await nextTick(); await vi.advanceTimersByTimeAsync(time); await nextTick() }
  const writes = ()=>app.request.mock.calls.filter(([,method])=>method==='PUT')
  return {ctx,draft,enabled,advance,writes,close(){scope.stop();vi.useRealTimers()}}
}

test('changing the active screen cancels the prior debounce instead of saving against the new target',async()=>{
  const {draft,ctx,advance,writes,close}=setup()
  try {
    draft.applyScreenScene(screen('a'.repeat(32)),scene(1))
    draft.editorChange(scene(2),'')
    await advance(DRAFT_AUTOSAVE_DELAY_MS-1)
    draft.applyScreenScene(screen('b'.repeat(32),7),scene(11))
    await advance(DRAFT_AUTOSAVE_DELAY_MS+5)
    assert.equal(writes().length,0)
    draft.editorChange(scene(12),'')
    await advance(DRAFT_AUTOSAVE_DELAY_MS)
    assert.deepEqual(writes(),[['/screens/'+'b'.repeat(32)+'/draft','PUT',{expectedVersion:7,scene:scene(12)}]])
    assert.equal(ctx.selected.value.version,8)
    assert.equal(ctx.draftDirty.value,false)
    assert.equal(ctx.notice.value,'草稿已自动保存')
  }finally{close()}
})

test('pending input suspends auto-save, and transport failure does not loop retries',async()=>{
  const {draft,ctx,advance,writes,close}=setup()
  try {
    draft.applyScreenScene(screen('c'.repeat(32)),scene(1))
    draft.editorChange(scene(2),'')
    ctx.pendingInputs.add('a:text')
    await advance(DRAFT_AUTOSAVE_DELAY_MS*2)
    assert.equal(writes().length,0)
    app.request.mockRejectedValueOnce(new Error('offline'))
    draft.editorChange(ctx.draftPreview.value,'a:text')
    await advance(DRAFT_AUTOSAVE_DELAY_MS)
    assert.equal(writes().length,1)
    assert.match(ctx.error.value,/自动保存已暂停/)
    assert.equal(ctx.draftDirty.value,true)
    await advance(DRAFT_AUTOSAVE_DELAY_MS*3)
    assert.equal(writes().length,1)
    await draft.save()
    assert.equal(writes().length,2)
    assert.equal(ctx.draftDirty.value,false)
  }finally{close()}
})
