import {elementPlusStub} from './helpers/elementPlusStub.mjs'
import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import {afterAll, beforeAll, test} from 'vitest'
import {installMockRendererRoot, mockRendererRoot} from './helpers/mockRendererRoot.mjs'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,nextTick,ref} from 'vue'

const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const point={id:'a'.repeat(32),code:'T1',name:'温度',type:'float64',unit:'℃',archived:true}
const fake={
 'echarts/core':`export function use(){} export function init(){return {setOption(option){globalThis.__chartOption=option},resize(){},dispose(){}}}`,
 'echarts/charts':'export const LineChart={}',
 'echarts/components':'export const GridComponent={},TooltipComponent={},DataZoomComponent={},LegendComponent={},AxisPointerComponent={}',
 'echarts/renderers':'export const CanvasRenderer={}',
 api:'export class ApiError extends Error {} export function request(...args){return globalThis.__historyQueryRequest(...args)} export function download(){throw Error("unexpected download")}',
 picker:`import {h} from 'vue';export default {props:['modelValue','disabled'],emits:['update:modelValue'],render(){return h('button',{type:'button',onClick:()=>this.$emit('update:modelValue',[globalThis.__historySelectedPoint||{id:'a'.repeat(32),code:'T1',name:'温度',type:'float64',unit:'℃',archived:true}])},'选择测点')}}`,
 groups:`export default {render(){return null}}`,
 // 用测试可控的 ref 代替真实 store，History 仍使用真实 time.ts 做换算。
 tz:`import {ref} from 'vue'; export const configuredTimeZone = globalThis.__tzRef; export const timeZoneLabel = ref(''); export function loadConfiguredTimeZone(){return Promise.resolve(globalThis.__tzRef.value)}`,
}
const bundle=await build({entryPoints:[resolve(root,'src/features/history/components/History.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[elementPlusStub,{name:'timezone-ui',setup(b){
 b.onResolve({filter:/^echarts\//},args=>({path:args.path,namespace:'test'}))
 b.onResolve({filter:/^(?:\.\.\/){3}shared\/api\/client$/},()=>({path:'api',namespace:'test'}))
 b.onResolve({filter:/^\.\/HistoryPointPicker\.vue$/},()=>({path:'picker',namespace:'test'}))
 b.onResolve({filter:/^\.\/TrendGroupList\.vue$/},()=>({path:'groups',namespace:'test'}))
 b.onResolve({filter:/^(?:\.\.\/){3}shared\/time\/timeZone$/},()=>({path:'tz',namespace:'test'}))
 b.onLoad({filter:/.*/,namespace:'test'},args=>({contents:fake[args.path],loader:'js'}))
 b.onLoad({filter:/\.vue$/},async args=>{const d=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return {contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(args.path)}})
}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
let restoreRoot
beforeAll(() => { restoreRoot = installMockRendererRoot() })
afterAll(() => { restoreRoot?.() })

class Node {
  getRootNode(){return mockRendererRoot()}
constructor(type){this.type=type;this.tagName=type.toUpperCase();this.children=[];this.parent=null;this.text='';this.props={};this.style={};this.value='';this.listeners={}}get options(){return this.children.filter(c=>c.type==='option')}addEventListener(k,fn){this.listeners[k]=fn}removeEventListener(){}setAttribute(){}removeAttribute(){}}
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v}})
const settle=async()=>{for(let i=0;i<20;i++){await Promise.resolve();await nextTick()}}
const nodes=(n,p)=>[n,...n.children.flatMap(c=>nodes(c,p))].filter(p)
const text=n=>[n.text,...n.children.map(text)].join(' ')
// 轻量渲染器没有 DOM；给 v-model 的根节点提供 activeElement。
const inputValue=el=>el.value

// 首次导入时 timeZone stub 需要已存在的 ref；后续用例复用同一个 ref。
globalThis.__tzRef = ref('Asia/Shanghai')
const {default:History}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)

const responseFor=()=>({items:[{pointId:point.id,samples:[{time:'2026-12-10T00:30:00Z',value:42,quality:'good'}]}],nextCursor:''})

test('历史页按系统配置时区解析输入、显示时间与图表坐标', async () => {
  const savedDocument=globalThis.document
  globalThis.document={activeElement:null}
  globalThis.__tzRef.value='Asia/Shanghai'
  globalThis.__historySelectedPoint=point
  const calls=[]
  globalThis.__historyQueryRequest=async(path,method,body)=>{calls.push({path,method,body});return responseFor()}
  const host=new Node('root')
  const app=renderer.createApp(History)
  try{
    app.mount(host);await settle()
    // 界面明确显示配置时区与 UTC 存储提示
    assert.match(text(host),/Asia\/Shanghai（UTC\+08:00）/)
    assert.match(text(host),/配置时区/)
    assert.match(text(host),/CSV 时间列为 UTC/)
    // datetime-local 的快速范围按配置时区生成，而不是浏览器本地时区
    const fields=()=>nodes(host,n=>n.type==='input'&&n.props.type==='datetime-local')
    assert.equal(fields().length,2)
    for(const [el,value] of fields().map((el,i)=>[el,i?'2026-12-10T09:00':'2026-12-10T08:00'])){el.value=value;el.listeners.input({target:el})}
    await settle()
    nodes(host,n=>n.type==='button'&&text(n).trim()==='选择测点')[0].props.onClick();await settle()
    nodes(host,n=>n.type==='form')[0].props.onSubmit({preventDefault(){}});await settle()
    // 上海墙上 08:00-09:00 换算为 UTC 00:00-01:00；展示时区不进入 API 载荷
    assert.equal(calls.length,1)
    assert.equal(calls[0].path,'/values/history')
    assert.equal(calls[0].body.start,'2026-12-10T00:00:00.000Z')
    assert.equal(calls[0].body.end,'2026-12-10T01:00:00.000Z')
    assert.equal('timeZone' in calls[0].body,false)
    // 结果时间按配置时区显示（UTC 00:30 -> 上海 08:30）
    assert.match(text(host),/08:30:00/)
    // 图表时间轴/缩放条/提示使用配置时区格式化函数
    const option=globalThis.__chartOption
    assert.equal(typeof option.xAxis.axisLabel.formatter,'function')
    const axisValue=Date.UTC(2026,11,10,0,30)
    assert.equal(option.xAxis.axisLabel.formatter(axisValue),'12/10 08:30')
    assert.equal(option.dataZoom[1].labelFormatter(axisValue),'12/10 08:30')
    assert.equal(option.tooltip.axisPointer.type,'cross')
    const tooltip=option.tooltip.formatter([{axisValue:axisValue-60000,seriesId:point.id,value:[axisValue,42]}])
    assert.match(tooltip,/2026年12月10日 08:30:00/)
    assert.match(tooltip,/<strong>T1<\/strong>.*42 ℃.*良好/)
    // User-facing metadata comes only from the known series and its stored sample.
    const unrelated = option.tooltip.formatter([{axisValue,seriesName:'<img src=x onerror=alert(1)>',value:[axisValue,42]}])
    assert.equal(unrelated,'')
  }finally{app.unmount();delete globalThis.__historyQueryRequest;globalThis.document=savedDocument}
})

test('切换系统时区后输入回填与结果重新格式化，无需重发请求', async () => {
  const savedDocument=globalThis.document
  globalThis.document={activeElement:null}
  globalThis.__tzRef.value='Asia/Shanghai'
  globalThis.__historySelectedPoint=point
  const calls=[]
  globalThis.__historyQueryRequest=async(path,method,body)=>{calls.push({path,method,body});return responseFor()}
  const host=new Node('root')
  const app=renderer.createApp(History)
  try{
    app.mount(host);await settle()
    const fields=()=>nodes(host,n=>n.type==='input'&&n.props.type==='datetime-local')
    for(const [el,value] of fields().map((el,i)=>[el,i?'2026-12-10T09:00':'2026-12-10T08:00'])){el.value=value;el.listeners.input({target:el})}
    await settle()
    nodes(host,n=>n.type==='button'&&text(n).trim()==='选择测点')[0].props.onClick();await settle()
    nodes(host,n=>n.type==='form')[0].props.onSubmit({preventDefault(){}});await settle()
    assert.equal(calls.length,1)
    assert.match(text(host),/08:30:00/)
    // 切换到 UTC：同一绝对范围回填为 00:00-01:00，已返回结果就地改为 00:30 显示
    globalThis.__tzRef.value='UTC';await settle()
    assert.equal(inputValue(fields()[0]),'2026-12-10T00:00')
    assert.equal(inputValue(fields()[1]),'2026-12-10T01:00')
    assert.match(text(host),/00:30:00/)
    assert.doesNotMatch(text(host),/筛选条件已改变/)
    // 展示时区变化不产生新请求；再次查询沿用新时区的墙上时间
    assert.equal(calls.length,1)
    nodes(host,n=>n.type==='form')[0].props.onSubmit({preventDefault(){}});await settle()
    assert.equal(calls.length,2)
    assert.equal(calls[1].body.start,'2026-12-10T00:00:00.000Z')
    assert.equal(calls[1].body.end,'2026-12-10T01:00:00.000Z')
    // 图表坐标随配置时区重新渲染
    assert.equal(globalThis.__chartOption.xAxis.axisLabel.formatter(Date.UTC(2026,11,10,0,30)),'12/10 00:30')
  }finally{app.unmount();delete globalThis.__historyQueryRequest;globalThis.__tzRef.value='Asia/Shanghai';globalThis.document=savedDocument}
})

// ---------------------------------------------------------------------------
// D11: a read-only runtime page must not read the admin /settings API. The
// configured IANA zone arrives with the authorized token exchange or with the
// runtime scene response header, and a failed load is shown explicitly.
// ---------------------------------------------------------------------------

async function buildRuntimeTimezoneBundle () {
  const bundle = await build({
    entryPoints: [resolve(root, 'src/features/runtime/Runtime.vue')],
    bundle: true, write: false, format: 'esm', platform: 'node', external: ['vue'], logLevel: 'silent',
    plugins: [{
      name: 'runtime-timezone-ui',
      setup (b) {
        b.onResolve({filter: /^timezone-probe$/},()=>({path:resolve(root,'src/shared/time/timeZone.ts')}))
        b.onResolve({filter: /^\.\/RuntimeScene\.vue$/}, () => ({path: 'scene', namespace: 'rt'}))
        b.onResolve({filter: /^\.\/Runtime(PointDetail|MultiHistory|ActionPopup)\.vue$/}, () => ({path: 'null', namespace: 'rt'}))
        b.onLoad({filter: /.*/, namespace: 'rt'}, args => ({
          contents: args.path === 'scene'
            ? 'import {h} from "vue";import {configuredTimeZone} from "timezone-probe";export default {props:["scene","samples"],render(){return h("div",{id:"runtime-samples","data-timezone":configuredTimeZone.value},JSON.stringify(this.samples))}}'
            : 'import {h} from "vue";export default {render(){return null}}',
          loader: 'js',
        }))
        b.onLoad({filter: /\.vue$/}, async args => {
          const descriptor = parse(await readFile(args.path, 'utf8'), {filename: args.path}).descriptor
          return {contents: compileScript(descriptor, {id: args.path, inlineTemplate: true}).content, loader: 'ts', resolveDir: dirname(args.path)}
        })
      },
    }],
  })
  const code = bundle.outputFiles[0].text.replaceAll('from "vue"', 'from ' + JSON.stringify(vueModuleURL()))
  return import('data:text/javascript;base64,' + Buffer.from(code).toString('base64'))
}
const {default: RuntimeTimezone} = await buildRuntimeTimezoneBundle()

function runtimeTimezoneHarness (options = {}) {
  const calls = []
  const original = {fetch: globalThis.fetch, location: globalThis.location, window: globalThis.window, document: globalThis.document, WebSocket: globalThis.WebSocket, history: globalThis.history}
  globalThis.history = {replaceState () {}}
  const win = new EventTarget(), doc = new EventTarget()
  doc.visibilityState = 'visible'
  globalThis.window = win
  globalThis.document = doc
  globalThis.location = {pathname: '/view/demo', search: '', hash: options.hash || '', protocol: 'http:', host: 'localhost'}
  delete globalThis.WebSocket
  const response = (data, status = 200, headers = {}) => ({ok: status >= 200 && status < 300, status, headers: {get: key => headers[key] || null}, json: async () => data})
  globalThis.fetch = async url => {
    const value = String(url)
    calls.push(value)
    if (value === '/api/v1/auth/me') return response({data: {initialized: true, authenticated: !!options.admin}})
    if (value === '/api/v1/settings') {
      if (options.settingsStatus) return response({error: {message: '读取设置失败'}}, options.settingsStatus)
      return response({data: {system: {settings: {timezone: options.settingsZone || 'UTC'}}}})
    }
    if (value === '/api/v1/runtime/demo/exchange') {
      if (options.exchangeStatus) return response({error: {message: '画面令牌无效'}}, options.exchangeStatus)
      const data = {slug: 'demo', version: 'a'.repeat(32), expiresMs: 1}
      if (options.exchangeZone) data.timezone = options.exchangeZone
      return response({data})
    }
    if (value === '/api/v1/runtime/demo/scene') {
      if (options.sceneStatus) return response({error: {message: '画面不可用'}}, options.sceneStatus)
      const headers = {'X-Scene-Version': 'a'.repeat(32)}
      if (options.sceneZone) headers['X-System-Timezone'] = options.sceneZone
      return response({data: {canvas: {width: 1, height: 1}, objects: []}}, 200, headers)
    }
    if (value.startsWith('/api/v1/runtime/demo/values?')) return response({data: {versionId: 'a'.repeat(32), items: []}})
    throw Error('unexpected fetch ' + value)
  }
  const host = new Node('root')
  const app = renderer.createApp(RuntimeTimezone)
  const restore = () => {
    Object.assign(globalThis, {fetch: original.fetch, location: original.location, window: original.window, document: original.document})
    if (original.history === undefined) delete globalThis.history
    else globalThis.history = original.history
    if (original.WebSocket === undefined) delete globalThis.WebSocket
    else globalThis.WebSocket = original.WebSocket
  }
  return {calls, host, app, restore}
}

async function mountRuntimeTimezone (options) {
  const harness = runtimeTimezoneHarness(options)
  harness.app.mount(harness.host)
  await settle()
  return harness
}

test('令牌兑换响应的时区用于运行页，且不读取管理员设置', async () => {
  const h = await mountRuntimeTimezone({hash: '#token=' + 'd'.repeat(64), exchangeZone: 'Asia/Shanghai'})
  try {
    assert.equal(nodes(h.host,n=>n.props.id==='runtime-samples')[0]?.props['data-timezone'],'Asia/Shanghai')
    assert.doesNotMatch(text(h.host), /Asia\/Shanghai/, 'pure runtime has no permanent timezone status row')
    assert.doesNotMatch(text(h.host), /未能读取服务端时区配置/)
    assert.equal(h.calls.includes('/api/v1/settings'), false, 'view session must never call the admin /settings API')
  } finally { h.app.unmount(); h.restore() }
})

test('兑换响应缺失时区时明确提示并按北京时间显示，不伪装成功', async () => {
  const h = await mountRuntimeTimezone({hash: '#token=' + 'd'.repeat(64)})
  try {
    assert.match(text(h.host), /未能读取服务端时区配置/)
    assert.equal(nodes(h.host,n=>n.props.id==='runtime-samples')[0]?.props['data-timezone'],'Asia/Shanghai')
    assert.equal(h.calls.includes('/api/v1/settings'), false)
  } finally { h.app.unmount(); h.restore() }
})

test('管理员读取设置失败时显示明确提示而不是静默回退', async () => {
  const h = await mountRuntimeTimezone({admin: true, settingsStatus: 500})
  try {
    assert.match(text(h.host), /未能读取服务端时区配置/)
    assert.match(text(h.host), /读取设置失败|时区配置/)
  } finally { h.app.unmount(); h.restore() }
})

test('管理员路径仍从 /settings 应用配置时区', async () => {
  const h = await mountRuntimeTimezone({admin: true, settingsZone: 'America/New_York'})
  try {
    assert.equal(nodes(h.host,n=>n.props.id==='runtime-samples')[0]?.props['data-timezone'],'America/New_York')
    assert.doesNotMatch(text(h.host), /未能读取服务端时区配置/)
    assert.ok(h.calls.includes('/api/v1/settings'), 'administrators keep reading the full settings document')
  } finally { h.app.unmount(); h.restore() }
})

test('刷新后跨页恢复只读会话并从场景响应取得时区', async () => {
  const h = await mountRuntimeTimezone({sceneZone: 'Asia/Shanghai'})
  try {
    assert.doesNotMatch(text(h.host), /画面访问验证/)
    assert.equal(nodes(h.host,n=>n.props.id==='runtime-samples')[0]?.props['data-timezone'],'Asia/Shanghai')
    assert.doesNotMatch(text(h.host), /Asia\/Shanghai/, 'pure runtime has no permanent timezone status row')
    assert.equal(h.calls.filter(path => path === '/api/v1/runtime/demo/scene').length, 1)
    assert.equal(h.calls.includes('/api/v1/settings'), false, 'a restored view session must not call /settings')
  } finally { h.app.unmount(); h.restore() }
})

test('令牌兑换失败显示明确错误，不进入只读画面', async () => {
  const h = await mountRuntimeTimezone({hash: '#token=' + 'd'.repeat(64), exchangeStatus: 401})
  try {
    assert.match(text(h.host), /画面令牌无效/)
    assert.match(text(h.host), /画面访问验证/)
    assert.doesNotMatch(text(h.host), /实时推送已连接/)
  } finally { h.app.unmount(); h.restore() }
})
