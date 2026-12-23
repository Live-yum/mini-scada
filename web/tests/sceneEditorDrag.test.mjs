import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import {elementPlusStub} from './helpers/elementPlusStub.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname, resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse, compileScript} from '@vue/compiler-sfc'
import {createRenderer, nextTick} from 'vue'

// 拖拽回归（组件级，走真实 Screens/SceneEditor 与 Leafer 拖拽事件）：
// 拖拽结束必须把“世界增量”（shape.x - 初始显示框 box.x）加到 transform[4]/[5]，
// 不能用 box.x 或 transform[4] 当平移量。镜像对象在编辑器里是只读的（不参与
// 拖拽），所以这里覆盖实际可达路径：单对象旋转拖拽与旋转 leader 的多选拖拽。
const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const virtual = {
  'leafer-ui': `
    export const Run = undefined; export class Leafer { constructor(){this.shapes=[];globalThis.__editorTestDraw=this} add(s){this.shapes.push(s)} remove(s){const i=this.shapes.indexOf(s);if(i>=0)this.shapes.splice(i,1)} destroy(){} }
    class Shape { constructor(p){Object.assign(this,p);this.handlers={}} on(k,f){this.handlers[k]=f} }
    export class Rect extends Shape {} export class Ellipse extends Shape {} export class Text extends Shape {} export class Image extends Shape {} export class Line extends Shape {} export class Group extends Shape { children=[];add(child){this.children.push(child)} }
    export const PointerEvent={DOWN:'down'}, DragEvent={DRAG:'drag',END:'end'}
  `,
  'vue-router': `export function useRouter(){return globalThis.__editorTestRouter}`,
  'test-api': `export function request(...args){return globalThis.__editorTestRequest(...args)} export function upload(){throw Error('unexpected upload')}`,
  'test-stub': `export default {render(){return null}}`,
}
const result = await build({
  entryPoints: [resolve(root, 'src/features/screens/pages/Screens.vue')], bundle: true, write: false, format: 'esm', platform: 'node', external: ['vue'], logLevel: 'silent',
  plugins: [elementPlusStub, {name: 'editor-test', setup(b){
    b.onResolve({filter: /^(leafer-ui|vue-router)$/}, args => ({path: args.path, namespace: 'test-virtual'}))
    b.onResolve({filter: /^(?:\.\.\/)+(?:shared\/)?api\/client$/}, () => ({path: 'test-api', namespace: 'test-virtual'}))
    b.onResolve({filter: /(?:ScenePreview|ScreenVersions|SceneJsonEditor|TransformEditor)\.vue$/}, () => ({path: 'test-stub', namespace: 'test-virtual'}))
    b.onLoad({filter: /.*/, namespace: 'test-virtual'}, args => ({contents: virtual[args.path], loader: 'js'}))
    b.onLoad({filter: /\.vue$/}, async args => {
      const source = await readFile(args.path, 'utf8'), descriptor = parse(source, {filename: args.path}).descriptor
      return {contents: compileScript(descriptor, {id: args.path, inlineTemplate: true}).content, loader: 'ts', resolveDir: resolve(args.path, '..')}
    })
  }}],
})
const vueURL = vueModuleURL()
const code = result.outputFiles[0].text.replaceAll('from "vue"', 'from ' + JSON.stringify(vueURL))
const {default: Screens} = await import('data:text/javascript;base64,' + Buffer.from(code).toString('base64'))

class Node {
  constructor(type){this.type=type;this.children=[];this.props={};this.parent=null;this.text='';this.style={};this.dataset={};this.value='';this.listeners={};this.tagName=type.toUpperCase()}
  get options(){return this.children.filter(child => child.type === 'option')}
  addEventListener(name, fn){(this.listeners[name] ??= []).push(fn)}
  removeEventListener(){}
  setAttribute(name, value){this.props[name] = value}
  removeAttribute(name){delete this.props[name]}
}
class Input extends Node {}
const renderer = createRenderer({
  createElement(type){return type === 'input' ? new Input(type) : new Node(type)},
  createText(text){const n = new Node('#text');n.text = text;return n},
  createComment(text){const n = new Node('#comment');n.text = text;return n},
  setText(n, text){n.text = text}, setElementText(n, text){n.text = text;n.children = []},
  parentNode(n){return n.parent}, nextSibling(n){if(!n.parent)return null;const list = n.parent.children;return list[list.indexOf(n) + 1] || null},
  insert(n, parent, anchor){if(n.parent){const index = n.parent.children.indexOf(n);if(index >= 0)n.parent.children.splice(index, 1)};n.parent = parent;const index = anchor ? parent.children.indexOf(anchor) : -1;if(index < 0)parent.children.push(n);else parent.children.splice(index, 0, n)},
  remove(n){if(n.parent){const index = n.parent.children.indexOf(n);if(index >= 0)n.parent.children.splice(index, 1);n.parent = null}},
  patchProp(n, key, old, value){n.props[key] = value;if(key === 'value')n.value = value;if(key === 'data-editor-key')n.dataset.editorKey = value},
})
const settle = async () => {for(let i = 0; i < 6; i++){await Promise.resolve();await nextTick()}}
function nodes(root, match){return [root, ...root.children.flatMap(child => nodes(child, match))].filter(match)}
function label(n){return [n.text, ...n.children.map(label)].join('')}
function click(n){assert.ok(n, 'control exists');const f = n.props.onClick;assert.equal(typeof f, 'function');f({target: n, preventDefault(){}, stopPropagation(){}})}
function button(root, text){return nodes(root, n => n.type === 'button' && label(n) === text)[0]}
function shapeOf(name){return globalThis.__editorTestDraw.shapes.find(shape => shape.name === name)}

const screenID = '11111111111111111111111111111111', draftID = '22222222222222222222222222222222'
const rotatedID = 'a'.repeat(32), plainID = 'b'.repeat(32)
// 旋转 90°：objectDisplayBox = {x:55, y:5, width:40, height:20, rotation:90}，matrix[4]=85。
const rotated = {id: rotatedID, type: 'rect', layerId: 'main', z: 0, transform: [0, 1, -1, 0, 85, -5], geometry: {width: 40, height: 20}, style: {fill: '#ffffff'}, bindings: [], actions: []}
const plain = {id: plainID, type: 'rect', layerId: 'main', z: 1, transform: [1, 0, 0, 1, 10, 30], geometry: {width: 20, height: 10}, style: {fill: '#eeeeee'}, bindings: [], actions: []}
const textID = 'c'.repeat(32)
const textObject = {id:textID,type:'text',layerId:'main',z:2,transform:[1,0,0,1,10,60],geometry:{width:120,height:32,text:'标题'},style:{fill:'#172b3a',fontSize:20},bindings:[],actions:[]}
const baseScene = {schemaVersion: 1, mode: 'editable', canvas: {width: 320, height: 240}, layers: [{id: 'main'}], assets: [], objects: [rotated, plain, textObject]}

async function openScene(sceneDocument=baseScene){
  globalThis.HTMLInputElement = Input
  globalThis.window = {addEventListener(){}, removeEventListener(){}}
  globalThis.document = {activeElement: null}
  globalThis.confirm = () => true
  const state = {version: 1, puts: []}
  const screen = () => ({id: screenID, name: 'drag', slug: 'drag', mode: 'editable', version: state.version, draftVersionId: draftID, publishedVersionId: ''})
  globalThis.__editorTestRouter = {beforeEach(){return () => {}}}
  globalThis.__editorTestRequest = async (path, method = 'GET', body) => {
    if(path === '/screens' || path.startsWith('/screens?')) return {items: [screen()], total: 1, page: 1, pageSize: 200}
    if(path === '/screens/' + screenID) return screen()
    if(path === '/imports') return {items: []}
    if(path === '/screens/folders') return {items: []}
    if(path === '/settings') return {}
    if(path === '/screens/' + screenID + '/draft' && method === 'GET') return {scene: structuredClone(sceneDocument), versionId: draftID, screenVersion: state.version}
    if(path === '/screens/' + screenID + '/draft' && method === 'PUT'){state.puts.push(structuredClone(body));state.version++;return {versionId: draftID}}
    throw Error('unexpected request ' + method + ' ' + path)
  }
  const host = new Node('root'), app = renderer.createApp(Screens)
  app.mount(host);await settle();click(button(host, '编辑草稿'));await settle()
  return {host, state, close(){app.unmount();delete globalThis.__editorTestRouter;delete globalThis.__editorTestRequest;delete globalThis.__editorTestDraw;delete globalThis.confirm;delete globalThis.window;delete globalThis.document;delete globalThis.HTMLInputElement}}
}

test('dragging a rotated object adds the world delta to transform[4]/[5] and keeps its linear part', async () => {
  const {host, state, close} = await openScene()
  try {
    const canvas = globalThis.__editorTestDraw
    const leader = shapeOf(rotatedID)
    assert.ok(leader, '旋转对象被绘制')
    assert.equal(leader.x, 55, '旋转显示框左上角 = centerX-width/2，不是 matrix[4]=85')
    assert.equal(leader.y, 5)
    leader.handlers.down()
    await settle()
    const overlays=canvas.shapes.filter(s=>!s.name).map(s=>({s,x:s.x,y:s.y}))
    assert.ok(overlays.some(({s})=>s.cursor?.includes('resize')))
    for(const [dx,dy] of [[4,-3],[10,5]]){
      leader.x=55+dx;leader.y=5+dy;leader.handlers.drag()
      for(const {s,x,y} of overlays){
        assert.equal(s.x,x+dx)
        assert.equal(s.y,y+dy)
      }
    }
    leader.handlers.end()
    await settle()
    const redrawn = shapeOf(rotatedID)
    assert.equal(globalThis.__editorTestDraw, canvas, '移动不重新创建画布')
    assert.equal(redrawn, leader, '移动沿用同一图元节点')
    assert.equal(redrawn.x, 65, '拖拽 (+10,+5) 后显示框只右移 10')
    assert.equal(redrawn.y, 10, '拖拽 (+10,+5) 后显示框只下移 5')
    click(button(host, '保存草稿'));await settle()
    assert.equal(state.puts.length, 1)
    assert.deepEqual(state.puts[0].scene.objects.find(object => object.id === rotatedID).transform, [0, 1, -1, 0, 95, 0], '世界增量写到 transform[4]/[5]，旋转矩阵不变')
  } finally { close() }
})

test('editing a rotated object position retains the node and resets its subsequent drag baseline', async () => {
  const {host, state, close} = await openScene()
  try {
    const canvas = globalThis.__editorTestDraw, leader = shapeOf(rotatedID)
    leader.handlers.down(); await settle()
    for (const [key, value] of [['x','105'], ['y','15']]) {
      const field = nodes(host, n => n.type === 'input' && n.props['data-editor-key'] === `${rotatedID}:${key}`)[0]
      assert.ok(field, `missing ${key} field`)
      field.props.onChange({target:{dataset:{editorKey:`${rotatedID}:${key}`},value}})
      await settle()
    }
    assert.equal(globalThis.__editorTestDraw, canvas)
    assert.equal(shapeOf(rotatedID), leader)
    assert.equal(leader.x, 75)
    assert.equal(leader.y, 25)
    leader.x += 10; leader.y -= 5; leader.handlers.end(); await settle()
    assert.equal(leader.x, 85)
    assert.equal(leader.y, 20)
    click(button(host, '保存草稿')); await settle()
    assert.deepEqual(state.puts.at(-1).scene.objects.find(object => object.id === rotatedID).transform, [0, 1, -1, 0, 115, 10])
  } finally { close() }
})

test('font-size edits retain the Leafer canvas and every unaffected scene node', async () => {
  const {host, close} = await openScene()
  try {
    const canvas = globalThis.__editorTestDraw
    const retainedRect = shapeOf(plainID), textNode = shapeOf(textID)
    assert.ok(retainedRect && textNode)
    textNode.handlers.down()
    await settle()
    const field = nodes(host, n => n.type === 'input' && n.props['data-editor-key'] === `${textID}:fontSize`)[0]
    assert.ok(field, '字号属性输入存在')
    field.props.onChange({target:{dataset:{editorKey:`${textID}:fontSize`},value:'36'}})
    await settle()
    assert.equal(globalThis.__editorTestDraw, canvas, '字号修改不重建 Leafer 实例')
    assert.equal(shapeOf(textID), textNode, '字号修改复用原 Text 节点')
    assert.equal(textNode.fontSize, 36, '字号写入现有 Text 节点')
    assert.equal(shapeOf(plainID), retainedRect, '无关图元节点保持不变')
    assert.equal(canvas.shapes.filter(shape => shape.name === plainID).length, 1, '无关节点没有重复挂载')
  } finally { close() }
})

test('ordinary primitive style edits patch the existing node without recreating peers', async () => {
  const {host, close} = await openScene()
  try {
    const canvas = globalThis.__editorTestDraw
    const retainedRect = shapeOf(plainID), editedRect = shapeOf(rotatedID)
    editedRect.handlers.down()
    await settle()
    const field = nodes(host, n => n.type === 'input' && n.props['data-editor-key'] === `${rotatedID}:fill`)[0]
    assert.ok(field, '填充颜色属性输入存在')
    field.props.onChange({target:{dataset:{editorKey:`${rotatedID}:fill`},value:'#ff0000'}})
    await settle()
    assert.equal(globalThis.__editorTestDraw, canvas, '普通样式修改不重建 Leafer')
    assert.equal(shapeOf(rotatedID), editedRect, '修改后的矩形复用原节点')
    assert.equal(editedRect.fill, '#ff0000', '新颜色写入现有节点')
    assert.equal(shapeOf(plainID), retainedRect, '其他图元实例不变')
    assert.equal(canvas.shapes.filter(shape => shape.name === plainID).length, 1)
  } finally { close() }
})

test('5000-object canvas keeps untouched node instances during a targeted style patch', async () => {
  const objects = Array.from({length:5000}, (_,index)=>({
    id:`large-${index}`,type:'rect',layerId:'main',z:index,
    transform:[1,0,0,1,(index%100)*12,Math.floor(index/100)*12],
    geometry:{width:10,height:10},style:{fill:'#eeeeee'},bindings:[],actions:[],
  }))
  const largeScene={...baseScene,objects}
  const {host,close}=await openScene(largeScene)
  try {
    const canvas=globalThis.__editorTestDraw
    const edited=shapeOf('large-2500'),untouched=shapeOf('large-4000')
    assert.ok(edited&&untouched)
    edited.handlers.down();await settle()
    const field=nodes(host,n=>n.type==='input'&&n.props['data-editor-key']==='large-2500:fill')[0]
    assert.ok(field)
    field.props.onChange({target:{dataset:{editorKey:'large-2500:fill'},value:'#00aa55'}})
    await settle()
    assert.equal(globalThis.__editorTestDraw,canvas)
    assert.equal(shapeOf('large-2500'),edited)
    assert.equal(shapeOf('large-4000'),untouched)
    assert.equal(edited.fill,'#00aa55')
    assert.equal(canvas.shapes.filter(shape=>shape.name==='large-4000').length,1)
  } finally {close()}
})

test('multi-select drag uses the leader world delta and moves every movable object', async () => {
  const {host, state, close} = await openScene()
  try {
    const canvas = globalThis.__editorTestDraw
    const leader = shapeOf(rotatedID), follower = shapeOf(plainID)
    assert.ok(leader && follower)
    follower.handlers.down()
    await settle()
    leader.handlers.down({shiftKey: true})
    await settle()
    leader.handlers.down()
    await settle()
    const grips=canvas.shapes.filter(s=>!s.name).map(s=>[s,s.x])
    assert.ok(grips.length>=3)
    leader.x += 10
    leader.handlers.drag()
    assert.equal(follower.x,20)
    for(const [s,x] of grips)assert.equal(s.x,x+10)
    leader.handlers.end()
    await settle()
    assert.equal(globalThis.__editorTestDraw, canvas)
    assert.equal(shapeOf(rotatedID), leader)
    assert.equal(shapeOf(plainID), follower)
    assert.equal(shapeOf(rotatedID).x, 65, '旋转 leader 多选拖拽后显示框右移 10')
    assert.equal(shapeOf(plainID).x, 20, '普通对象按同一世界增量右移 10')
    click(button(host, '保存草稿'));await settle()
    assert.equal(state.puts.length, 1)
    const objects = state.puts[0].scene.objects
    assert.deepEqual(objects.find(object => object.id === rotatedID).transform, [0, 1, -1, 0, 95, -5], '旋转对象按世界增量平移')
    assert.deepEqual(objects.find(object => object.id === plainID).transform, [1, 0, 0, 1, 20, 30], '普通对象按同一世界增量平移')
  } finally { close() }
})

test('selecting from the object list keeps the existing Leafer canvas and scene nodes', async () => {
  const {host, close} = await openScene()
  try {
    const canvas = globalThis.__editorTestDraw
    const firstShape = shapeOf(rotatedID)
    const row = nodes(host, n => n.type === 'button' && n.props['data-object-id'] === rotatedID)[0]
    assert.ok(row?.props.title&&!row.props.title.includes(rotatedID),'readable label does not display the internal ID')
    assert.ok(firstShape)
    click(row)
    await settle()
    assert.equal(globalThis.__editorTestDraw, canvas, 'selection updates overlays without recreating the canvas')
    assert.equal(shapeOf(rotatedID), firstShape)
  } finally { close() }
})

test('insert, delete, undo and redo retain neighbours and route events to the restored document', async()=>{
 const {host,state,close}=await openScene()
 try{
  const before=shapeOf(plainID),canvas=globalThis.__editorTestDraw
  await placeShape(host,'矩形')
  assert.equal(shapeOf(plainID),before)
  click(button(host,'删除图元'));await settle()
  assert.equal(shapeOf(plainID),before)
  click(button(host,'撤销'));await settle()
  assert.equal(shapeOf(plainID),before)
  click(button(host,'重做'));await settle()
  assert.equal(shapeOf(plainID),before)
  assert.equal(globalThis.__editorTestDraw,canvas)
  before.handlers.down();await settle()
  const x=before.x
  before.x+=18;before.handlers.end();await settle()
  click(button(host,'保存草稿'));await settle()
  const saved=state.puts[0].scene.objects
  assert.equal(saved.length,baseScene.objects.length)
  assert.equal(saved.find(item=>item.id===plainID).transform[4],x+18)
 }finally{close()}
})

function keyboardViewport(host){
  const node=nodes(host,n=>n.type==='div'&&n.props['aria-label']==='组态画布')[0]
  assert.ok(node)
  assert.equal(node.props.tabindex,0)
  return node
}
function keyOn(viewport,key,overrides={}){
  let prevented=false
  viewport.props.onKeydown({target:viewport,currentTarget:viewport,key,preventDefault(){prevented=true},...overrides})
  return prevented
}

test('canvas-only arrow nudges retain the node, preserve rotation and are undoable',async()=>{
  const {host,state,close}=await openScene()
  try {
    const viewport=keyboardViewport(host)
    const leader=shapeOf(rotatedID),canvas=globalThis.__editorTestDraw
    leader.handlers.down();await settle()
    const input=nodes(host,n=>n.type==='input'&&n.props['data-editor-key']===rotatedID+':x')[0]
    for(const overrides of [{target:input},{target:host},{isComposing:true},{keyCode:229},{altKey:true},{ctrlKey:true},{metaKey:true}]){
      assert.equal(keyOn(viewport,'ArrowRight',overrides),false)
    }
    assert.equal(leader.x,55)
    assert.equal(keyOn(viewport,'ArrowRight'),true)
    assert.equal(keyOn(viewport,'ArrowRight',{repeat:true}),true)
    assert.equal(keyOn(viewport,'ArrowUp',{shiftKey:true}),true)
    await settle()
    assert.equal(leader.x,56)
    assert.equal(leader.y,-5)
    assert.equal(shapeOf(rotatedID),leader)
    assert.equal(globalThis.__editorTestDraw,canvas)
    click(button(host,'撤销'));await settle()
    assert.equal(shapeOf(rotatedID).x,56)
    assert.equal(shapeOf(rotatedID).y,5)
    click(button(host,'重做'));await settle()
    click(button(host,'保存草稿'));await settle()
    assert.deepEqual(state.puts.at(-1).scene.objects.find(o=>o.id===rotatedID).transform,[0,1,-1,0,86,-15])
  }finally{close()}
})

test('a selected mixed layer or locked leaf does not move any part of the selection',async()=>{
  for(const patch of [{layerId:'upper'},{locked:true}]){
    const drawing={...baseScene,layers:[{id:'main'},{id:'upper'}],objects:[rotated,{...plain,...patch}]}
    const {host,state,close}=await openScene(drawing)
    try{
      const viewport=keyboardViewport(host),leader=shapeOf(rotatedID),peer=shapeOf(plainID)
      leader.handlers.down()
      peer.handlers.down({ctrlKey:true})
      await settle()
      const x=leader.x,peerX=peer.x
      assert.equal(keyOn(viewport,'ArrowRight'),true)
      await settle()
      assert.equal(leader.x,x)
      assert.equal(peer.x,peerX)
      assert.match(label(host),/未修改选区/)
      assert.equal(state.puts.length,0)
    }finally{close()}
  }
})

test('a click arms no persistent drag and arrows move a safely editable imported group as a whole',async()=>{
  const group={id:'symbol',type:'group',layerId:'main',z:0,transform:[1,0,0,1,0,0],geometry:{width:0,height:0},style:{},compat:{source:{a:{'mgp.type':33}}}}
  const drawing={...baseScene,objects:[group,{...plain,parentId:'symbol'},{...textObject,parentId:'symbol'}]}
  const {host,state,close}=await openScene(drawing)
  try{
    const viewport=keyboardViewport(host),leader=shapeOf(plainID),peer=shapeOf(textID)
    leader.handlers.down();await settle()
    // While a pointer drag is armed, keys must not race it.
    assert.equal(keyOn(viewport,'ArrowRight'),false)
    viewport.props.onPointerup({target:viewport})
    const initial=[leader.x,peer.x]
    assert.equal(keyOn(viewport,'ArrowRight',{shiftKey:true}),true)
    await settle()
    assert.deepEqual([leader.x,peer.x],initial.map(x=>x+10))
    click(button(host,'保存草稿'));await settle()
    const saved=state.puts.at(-1).scene.objects
    assert.deepEqual(saved[0].transform,group.transform)
    for(const object of saved.slice(1)){
      assert.equal(object.parentId,'symbol')
      assert.equal(object.transform[4],20)
    }
  }finally{close()}
})

async function placeShape(host,tool){
  click(button(host,tool));await settle()
  const canvas=nodes(host,n=>n.props?.['aria-label']==='组态画布')[0]
  canvas.props.onKeydown({target:canvas,currentTarget:canvas,key:'Enter',preventDefault(){}})
  await settle()
}
