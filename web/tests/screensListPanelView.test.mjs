import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import {elementPlusStub} from './helpers/elementPlusStub.mjs'
import {afterAll, beforeAll, test} from 'vitest'
import {installMockRendererRoot, mockRendererRoot} from './helpers/mockRendererRoot.mjs'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname, resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse, compileScript} from '@vue/compiler-sfc'
import {createRenderer, h, nextTick, ref} from 'vue'

// ScreensListPanel 组件级回归：卡片/表格视图切换、aria-pressed、localStorage 持久化、
// 表格列与操作复用、搜索/空态在两种视图下语义不变。
const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const virtual = {
  'test-api': `export function request(...args){if(globalThis.__shareRequest)return globalThis.__shareRequest(...args);throw Error('unexpected request')} export function upload(){throw Error('unexpected upload')}`,
}
const entry = `
import ScreensListPanel from './src/components/screens/ScreensListPanel.vue'
import { screensContextKey } from './src/features/screens/screensContext'
export { screensContextKey }
export default ScreensListPanel
`
const result = await build({
  stdin: {contents: entry, resolveDir: root, sourcefile: 'screens-list-panel-host.js', loader: 'js'},
  bundle: true, write: false, format: 'esm', platform: 'node', external: ['vue'], logLevel: 'silent',
  plugins: [elementPlusStub, {name: 'screens-list-panel-test', setup(b){
    b.onResolve({filter: /^(?:\.\.\/)+(?:shared\/)?api\/client$/}, () => ({path: 'test-api', namespace: 'test-virtual'}))
    b.onLoad({filter: /.*/, namespace: 'test-virtual'}, args => ({contents: virtual[args.path], loader: 'js'}))
    b.onLoad({filter: /\.vue$/}, async args => {
      const source = await readFile(args.path, 'utf8'), descriptor = parse(source, {filename: args.path}).descriptor
      return {contents: compileScript(descriptor, {id: args.path, inlineTemplate: true}).content, loader: 'ts', resolveDir: resolve(args.path, '..')}
    })
  }}],
})
const code = result.outputFiles[0].text.replaceAll('from "vue"', 'from ' + JSON.stringify(vueModuleURL()))
const {default: ScreensListPanel, screensContextKey} = await import('data:text/javascript;base64,' + Buffer.from(code).toString('base64'))

let restoreRoot
beforeAll(() => { restoreRoot = installMockRendererRoot() })
afterAll(() => { restoreRoot?.() })

class Node {
  getRootNode(){return mockRendererRoot()}

  constructor(type){this.type=type;this.children=[];this.props={};this.parent=null;this.text='';this.style={};this.dataset={};this.value='';this.listeners={};this.tagName=type.toUpperCase()}
  get options(){return this.children.filter(child => child.type === 'option')}
  addEventListener(){} removeEventListener(){} setAttribute(){} removeAttribute(){}
}
const renderer = createRenderer({
  createElement(type){return new Node(type)}, createText(text){const n = new Node('#text');n.text = text;return n}, createComment(text){const n = new Node('#comment');n.text = text;return n},
  setText(n, text){n.text = text}, setElementText(n, text){n.text = text;n.children = []},
  parentNode(n){return n.parent}, nextSibling(n){if(!n.parent)return null;const list = n.parent.children;return list[list.indexOf(n) + 1] || null},
  insert(n, parent, anchor){if(n.parent){const index = n.parent.children.indexOf(n);if(index >= 0)n.parent.children.splice(index, 1)};n.parent = parent;const index = anchor ? parent.children.indexOf(anchor) : -1;if(index < 0)parent.children.push(n);else parent.children.splice(index, 0, n)},
  remove(n){if(n.parent){const index = n.parent.children.indexOf(n);if(index >= 0)n.parent.children.splice(index, 1);n.parent = null}},
  patchProp(n, key, old, value){n.props[key] = value;if(key === 'value')n.value = value},
})
const settle = async () => {for(let i = 0; i < 6; i++){await Promise.resolve();await nextTick()}}
function nodes(root, match){return [root, ...root.children.flatMap(child => nodes(child, match))].filter(match)}
function label(n){return [n.text, ...n.children.map(label)].join('')}
function button(root, text){return nodes(root, n => n.type === 'button' && label(n).trim() === text)[0]}
function click(n){assert.ok(n, 'control exists');const f = n.props.onClick;assert.equal(typeof f, 'function');f({target: n, preventDefault(){}, stopPropagation(){}})}

const SCREENS_VIEW_KEY = 'miniscada.screens.view'
const screenA = {id: 'a'.repeat(32), name: '泵站画面', slug: 'pump-a', mode: 'editable', version: 2, draftVersionId: 'd'.repeat(32), publishedVersionId: ''}
const screenB = {id: 'b'.repeat(32), name: '发布画面', slug: 'pub-b', mode: 'hybrid', version: 5, draftVersionId: 'e'.repeat(32), publishedVersionId: 'f'.repeat(32)}
const memoryStorage = (initial = {}) => {
  const data = new Map(Object.entries(initial))
  return {data, getItem: key => (data.has(key) ? data.get(key) : null), setItem: (key, value) => {data.set(key, String(value))}}
}
async function mountPanel(items = [screenA, screenB], storage, folderItems = []) {
  globalThis.window = {addEventListener(){}, removeEventListener(){}, ...(storage ? {localStorage: storage} : {})}
  globalThis.document = {activeElement: null}
  const context = {
    screens: ref(items), folders: ref(folderItems), selected: ref(null), pending: ref([]), busy: ref(false), error: ref(''), notice: ref(''),
    execute: async fn => {await fn()}, loadScreens: async () => {}, loadFolders: async () => {}, flow: {},
  }
  const host = new Node('root'), app = renderer.createApp(ScreensListPanel, {onOpen: screen => {globalThis.__screenListOpened = screen}})
  app.provide(screensContextKey, context)
  app.component('router-link', {props: ['to'], render(){return h('a', {href: typeof this.to === 'string' ? this.to : '#'}, this.$slots.default ? this.$slots.default() : [])}})
  app.mount(host)
  await settle()
  return {host, app, context, close(){app.unmount();delete globalThis.window;delete globalThis.document;delete globalThis.__screenListOpened}}
}

test('a failed thumbnail can be retried and a newer version is loaded automatically', async () => {
  const panel = await mountPanel([{...screenA}], memoryStorage())
  try {
    const {host,context} = panel
    let img=nodes(host,n=>n.type==='img' && n.props.alt==='泵站画面 预览')[0]
    assert.ok(img)
    const originalURL=img.props.src
    img.props.onError(); await settle()
    assert.equal(nodes(host,n=>n.type==='img' && n.props.alt==='泵站画面 预览').length,0)
    click(button(host,'重试预览')); await settle()
    img=nodes(host,n=>n.type==='img' && n.props.alt==='泵站画面 预览')[0]
    assert.equal(img.props.src,originalURL)
    img.props.onError(); await settle()
    context.screens.value=[{...screenA,version:3}]; await settle()
    img=nodes(host,n=>n.type==='img' && n.props.alt==='泵站画面 预览')[0]
    assert.ok(img)
    assert.notEqual(img.props.src,originalURL)
  } finally {panel.close()}
})

test('cards are the default view and the switch group exposes aria-pressed state', async () => {
  const storage = memoryStorage()
  const panel = await mountPanel([screenA, screenB], storage)
  try {
    const {host} = panel
    assert.equal(nodes(host, n => n.type === 'article').length, 2, 'two screen cards')
    assert.equal(nodes(host, n => n.type === 'table').length, 0, 'no table in card view')
    assert.equal(button(host, '卡片').props['aria-pressed'], true)
    assert.equal(button(host, '表格').props['aria-pressed'], false)
    assert.equal(storage.getItem(SCREENS_VIEW_KEY), null, 'the default view is not written until the user switches')
    assert.match(label(host), /泵站画面/)
    assert.match(label(host), /发布画面/)
  } finally {panel.close()}
})

test('switching to the table view renders the required columns, status tags and reused actions', async () => {
  const storage = memoryStorage()
  const panel = await mountPanel([screenA, screenB], storage)
  try {
    const {host} = panel
    click(button(host, '表格')); await settle()
    assert.equal(nodes(host, n => n.type === 'article').length, 0, 'cards are replaced by the table')
    const table = nodes(host, n => n.type === 'table')[0]
    assert.ok(table, 'table exists')
    assert.ok(nodes(host, n => n.type === 'div' && n.props.class === 'table-wrap screens-table')[0], 'narrow screens get the horizontally scrollable table wrapper')
    assert.deepEqual(nodes(table, n => n.type === 'th').map(label), ['名称', '目录', '模式', '草稿/发布状态', '版本', '更新时间', '操作'])
    const bodyRows = nodes(nodes(table, n => n.type === 'tbody')[0], n => n.type === 'tr')
    assert.equal(bodyRows.length, 2, 'one row per screen')
    assert.match(label(bodyRows[0]), /泵站画面/)
    assert.match(label(bodyRows[0]), /pump-a/)
    assert.match(label(bodyRows[0]), /根目录/)
    assert.match(label(bodyRows[0]), /可编辑/)
    assert.match(label(bodyRows[0]), /草稿/)
    assert.match(label(bodyRows[0]), /未发布/)
    assert.match(label(bodyRows[0]), /v2/)
    assert.match(label(bodyRows[0]), /编辑草稿/)
    assert.match(label(bodyRows[0]), /版本/)
    assert.match(label(bodyRows[0]), /重命名/)
    assert.match(label(bodyRows[0]), /移动/)
    assert.match(label(bodyRows[0]), /复制/)
    assert.match(label(bodyRows[0]), /删除/)
    assert.doesNotMatch(label(bodyRows[0]), /打开运行画面/)
    assert.match(label(bodyRows[1]), /发布画面/)
    assert.match(label(bodyRows[1]), /混合/)
    assert.match(label(bodyRows[1]), /已发布/)
    assert.match(label(bodyRows[1]), /v5/)
    assert.match(label(bodyRows[1]), /打开运行画面/)
    assert.equal(storage.getItem(SCREENS_VIEW_KEY), 'table')
    assert.equal(button(host, '表格').props['aria-pressed'], true)
    assert.equal(button(host, '卡片').props['aria-pressed'], false)
  } finally {panel.close()}
})

test('the table view reuses the existing open action and keeps the search filter working', async () => {
  const panel = await mountPanel([screenA, screenB], memoryStorage())
  try {
    const {host} = panel
    click(button(host, '表格')); await settle()
    const search = nodes(host, n => n.type === 'input' && n.props['aria-label'] === '搜索画面名称或标识')[0]
    assert.ok(search, 'search input exists')
    search.props['onUpdate:modelValue']('发布'); await settle()
    const table = nodes(host, n => n.type === 'table')[0]
    const bodyRows = nodes(nodes(table, n => n.type === 'tbody')[0], n => n.type === 'tr')
    assert.equal(bodyRows.length, 1, 'search filters the table rows exactly like the cards')
    assert.match(label(bodyRows[0]), /发布画面/)
    assert.doesNotMatch(label(host), /泵站画面/)
    globalThis.__screenListOpened = undefined
    click(button(bodyRows[0], '编辑草稿')); await settle()
    assert.equal(globalThis.__screenListOpened && globalThis.__screenListOpened.id, screenB.id, '编辑草稿 emits the same open event as a card click')
  } finally {panel.close()}
})

test('folder and screen searches are independent while selected folders include descendants', async () => {
  const folderItems = [{id:'parent',name:'生产',version:1,createdMs:1}, {id:'child',parentId:'parent',name:'泵站',version:1,createdMs:1}, {id:'other',name:'消防',version:1,createdMs:1}]
  const panel = await mountPanel([{...screenA,folderId:'child'}, {...screenB,folderId:'other'}], memoryStorage(), folderItems)
  try {
    const {host}=panel
    const folderSearch=nodes(host,n=>n.type==='input'&&n.props['aria-label']==='搜索画面目录')[0]
    const screenSearch=nodes(host,n=>n.type==='input'&&n.props['aria-label']==='搜索画面名称或标识')[0]
    assert.ok(folderSearch);assert.ok(screenSearch)
    folderSearch.props['onUpdate:modelValue']('泵站');await settle()
    assert.ok(button(host,'生产'));assert.ok(button(host,'泵站'));assert.equal(button(host,'消防'),undefined)
    assert.equal(nodes(host,n=>n.type==='article').length,2,'directory search does not filter screens')
    screenSearch.props['onUpdate:modelValue']('发布');await settle()
    assert.equal(nodes(host,n=>n.type==='article').length,1)
    assert.ok(button(host,'泵站'),'screen search does not filter folders')
    screenSearch.props['onUpdate:modelValue']('');click(button(host,'生产'));await settle()
    const cards=nodes(host,n=>n.type==='article')
    assert.equal(cards.length,1);assert.match(label(cards[0]),/泵站画面/)
    folderSearch.props['onUpdate:modelValue']('');await settle();assert.ok(button(host,'消防'))
  } finally {panel.close()}
})

test('the chosen view is restored from localStorage on the next mount', async () => {
  const storage = memoryStorage()
  const first = await mountPanel([screenA], storage)
  try { click(button(first.host, '表格')); await settle() } finally {first.close()}
  assert.equal(storage.getItem(SCREENS_VIEW_KEY), 'table')
  const second = await mountPanel([screenA], storage)
  try {
    assert.equal(nodes(second.host, n => n.type === 'table').length, 1, 'table view restored')
    assert.equal(button(second.host, '表格').props['aria-pressed'], true)
    click(button(second.host, '卡片')); await settle()
    assert.equal(nodes(second.host, n => n.type === 'article').length, 1, 'switching back restores the cards')
    assert.equal(storage.getItem(SCREENS_VIEW_KEY), 'cards')
  } finally {second.close()}
})

test('broken or unavailable storage falls back to the card view without blocking the switch', async () => {
  const throwingRead = {getItem() {throw new Error('blocked')}, setItem() {}}
  const readPanel = await mountPanel([screenA], throwingRead)
  try {
    assert.equal(nodes(readPanel.host, n => n.type === 'article').length, 1, 'getItem failure keeps the default cards')
  } finally {readPanel.close()}
  const throwingWrite = {getItem: () => 'grid', setItem() {throw new Error('quota')}}
  const writePanel = await mountPanel([screenA], throwingWrite)
  try {
    click(button(writePanel.host, '表格')); await settle()
    assert.equal(nodes(writePanel.host, n => n.type === 'table').length, 1, 'setItem failure still switches in this session')
    assert.equal(button(writePanel.host, '表格').props['aria-pressed'], true)
  } finally {writePanel.close()}
  const corrupt = await mountPanel([screenA], memoryStorage({[SCREENS_VIEW_KEY]: 'grid'}))
  try {
    assert.equal(nodes(corrupt.host, n => n.type === 'article').length, 1, 'unknown stored values fall back to cards')
  } finally {corrupt.close()}
})

test('the empty state and the create/import entries are unchanged in both views', async () => {
  const panel = await mountPanel([], memoryStorage())
  try {
    const {host} = panel
    assert.match(label(host), /暂无画面；新建画面后在编辑器内导入 MGP\/HT 即可生成草稿/)
    assert.equal(nodes(host, n => n.type === 'table').length, 0, 'no table for an empty list')
    click(button(host, '表格')); await settle()
    assert.equal(nodes(host, n => n.type === 'table').length, 0, 'empty state stays above the view branch')
    assert.match(label(host), /暂无画面；新建画面后在编辑器内导入 MGP\/HT 即可生成草稿/)
    assert.ok(button(host, '新建图纸'), 'create entry stays available')
    assert.ok(button(host, '卡片'), 'view switch stays available when the list is empty')
  } finally {panel.close()}
})

test('card opens scoped sharing and unlimited links omit the expiry field', async()=>{
  const requests=[]
  globalThis.__shareRequest=async(path,method,body)=>{
    requests.push({path,method,body})
    return method==='POST'?{id:'test',token:'a'.repeat(64)}:{items:[]}
  }
  const panel=await mountPanel([screenB],memoryStorage())
  try {
    const {host}=panel
    click(nodes(host,n=>n.props.title==='免登录访问')[0])
    await settle()
    assert.equal(requests[0].path,'/screens/'+screenB.id+'/tokens')
    const field=type=>nodes(host,n=>n.type==='input'&&n.props.type===type)[0]
    assert.equal(Number(field('number').value),24)
    const input=field('number'),checkbox=field('checkbox')
    checkbox.props['onUpdate:modelValue'](true)
    await settle()
    assert.equal(field('number'),input)
    assert.equal(input.props.disabled,true)
    assert.equal(field('checkbox'),checkbox)
    assert.match(label(host),/自动续期/)
    globalThis.location={origin:'https://example.test'}
    nodes(host,n=>n.type==='form'&&label(n).includes('生成免登录链接'))[0].props.onSubmit({preventDefault(){}})
    await settle()
    assert.deepEqual(requests[1],{path:requests[0].path,method:'POST',body:{}})
    assert.equal(nodes(host,n=>n.props['aria-label']==='分享链接')[0].props.value,'https://example.test/view/pub-b#token='+'a'.repeat(64))
    click(nodes(host,n=>n.props['aria-label']==='关闭免登录访问')[0])
    await settle()
    assert.equal(nodes(host,n=>n.type==='dialog'&&n.props['aria-label']==='免登录访问 · '+screenB.name).length,0)
  } finally {panel.close();delete globalThis.__shareRequest;delete globalThis.location}
})
