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

// Exercise the production components with Vue's renderer. Leafer is replaced
// with a small event-capable canvas adapter because Node has no canvas or DOM.
const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const virtual = {
  'leafer-ui': `
    export class Leafer { constructor(){this.shapes=[];globalThis.__editorTestDraw=this} add(s){this.shapes.push(s)} remove(s){const i=this.shapes.indexOf(s);if(i>=0)this.shapes.splice(i,1)} destroy(){} }
    class Shape { constructor(p){Object.assign(this,p);this.handlers={}} on(k,f){this.handlers[k]=f} }
    export class Rect extends Shape {} export class Ellipse extends Shape {} export class Text extends Shape {} export class Image extends Shape {} export class Line extends Shape {} export class Group extends Shape { children=[];add(child){this.children.push(child)} }
    export const PointerEvent={DOWN:'down'}, DragEvent={END:'end'}
  `,
  'vue-router': `export function useRouter(){return globalThis.__editorTestRouter}`,
  'test-api': `export function request(...args){return globalThis.__editorTestRequest(...args)} export function upload(...args){return globalThis.__editorTestUpload(...args)}`,
  'test-stub': `export default {render(){return null}}`,
}
const result = await build({
  entryPoints:[resolve(root,'src/features/screens/pages/Screens.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',
  plugins:[elementPlusStub,{name:'editor-test',setup(b){
    b.onResolve({filter:/^(leafer-ui|vue-router)$/},args=>({path:args.path,namespace:'test-virtual'}))
    b.onResolve({filter:/^(?:\.\.\/)+(?:shared\/)?api\/client$/},()=>({path:'test-api',namespace:'test-virtual'}))
    b.onResolve({filter:/(?:ScenePreview|ScreenVersions)\.vue$/},()=>({path:'test-stub',namespace:'test-virtual'}))
    b.onLoad({filter:/.*/,namespace:'test-virtual'},args=>({contents:virtual[args.path],loader:'js'}))
    b.onLoad({filter:/\.vue$/},async args=>{
      const source=await readFile(args.path,'utf8'), descriptor=parse(source,{filename:args.path}).descriptor
      return {contents:compileScript(descriptor,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:resolve(args.path,'..')}
    })
  }}],
})

const vueURL=vueModuleURL()
const code=result.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueURL)}`)
const {default:Screens}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)

class Node {
  constructor(type){this.type=type;this.children=[];this.props={};this.parent=null;this.text='';this.style={};this.dataset={};this.value='';this.listeners={};this.tagName=type.toUpperCase()}
  get options(){return this.children.filter(child=>child.type==='option')}
  addEventListener(name, fn){(this.listeners[name]??=[]).push(fn)}
  removeEventListener(){}
  setAttribute(name,value){this.props[name]=value}
  removeAttribute(name){delete this.props[name]}
}
class Input extends Node {}
globalThis.HTMLInputElement=Input
globalThis.window={addEventListener(){},removeEventListener(){}}
globalThis.document={activeElement:null}
const renderer=createRenderer({
  createElement(type){return type==='input'?new Input(type):new Node(type)},
  createText(text){const n=new Node('#text');n.text=text;return n},
  createComment(text){const n=new Node('#comment');n.text=text;return n},
  setText(n,text){n.text=text},setElementText(n,text){n.text=text;n.children=[]},
  parentNode(n){return n.parent},nextSibling(n){if(!n.parent)return null;const list=n.parent.children;return list[list.indexOf(n)+1]||null},
  insert(n,parent,anchor){if(n.parent){const index=n.parent.children.indexOf(n);if(index>=0)n.parent.children.splice(index,1)};n.parent=parent;const index=anchor?parent.children.indexOf(anchor):-1;if(index<0)parent.children.push(n);else parent.children.splice(index,0,n)},
  remove(n){if(n.parent){const index=n.parent.children.indexOf(n);if(index>=0)n.parent.children.splice(index,1);n.parent=null}},
  patchProp(n,key,old,value){n.props[key]=value;if(key==='value')n.value=value;if(key==='data-editor-key')n.dataset.editorKey=value},
})
const settle=async()=>{for(let i=0;i<6;i++){await Promise.resolve();await nextTick()}}
function nodes(root,match){return [root,...root.children.flatMap(child=>nodes(child,match))].filter(match)}
function label(n){return [n.text,...n.children.map(label)].join('')}
function click(n){assert.ok(n, 'control exists');const f=n.props.onClick;assert.equal(typeof f,'function');f({target:n,preventDefault(){},stopPropagation(){}})}
function button(root,text){return nodes(root,n=>n.type==='button'&&label(n)===text)[0]}
function bindingSelect(root,name){const section=nodes(root,n=>n.type==='section'&&n.children.some(c=>c.type==='h3'&&label(c)==='手动添加测点绑定'))[0];assert.ok(section,'manual binding section exists');const field=nodes(section,n=>n.type==='label'&&label(n).startsWith(name))[0];assert.ok(field,`manual binding ${name} field exists`);return nodes(field,n=>n.type==='select')[0]}
function input(root,key){return nodes(root,n=>n.type==='input'&&n.dataset.editorKey===key)[0]}
function capture(root,target){const n=nodes(root,x=>typeof x.props.onInputCapture==='function')[0];assert.ok(n);n.props.onInputCapture({target})}

const idA='aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',idB='bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',idBad='cccccccccccccccccccccccccccccccc',idStyle='dddddddddddddddddddddddddddddddd'
const screenID='11111111111111111111111111111111',draftID='22222222222222222222222222222222'
const shape=(id,x)=>({id,type:'rect',layerId:'main',z:0,transform:[1,0,0,1,x,30],geometry:{width:20,height:10},style:{fill:'#ffffff'},bindings:[],actions:[]})
const baseScene={schemaVersion:1,mode:'editable',canvas:{width:320,height:240},layers:[{id:'main'}],assets:[],objects:[shape(idA,10),shape(idB,50),{...shape(idBad,90),geometry:null},{...shape(idStyle,130),style:[]}]}


test('undo and redo preserve unknown objects and are isolated across identical screens',async()=>{
  const otherID='33333333333333333333333333333333'
  const otherDraft='44444444444444444444444444444444'
  const state={puts:[],guard:null}
  const screens=[{id:screenID,name:'first',slug:'first',mode:'editable',version:1,draftVersionId:draftID,publishedVersionId:''},{id:otherID,name:'second',slug:'second',mode:'editable',version:1,draftVersionId:otherDraft,publishedVersionId:''}]
  globalThis.confirm=()=>true
  globalThis.__editorTestRouter={beforeEach(fn){state.guard=fn;return()=>{state.guard=null}}}
  globalThis.__editorTestRequest=async(path,method='GET',body)=>{
    if(path==='/screens'||path.startsWith('/screens?'))return {items:screens,total:screens.length,page:1,pageSize:200}
    if(path===`/screens/${screenID}`)return screens[0]
    if(path===`/screens/${otherID}`)return screens[1]
    if(path==='/imports')return {items:[]}
    if(path===`/screens/${screenID}/draft`&&method==='GET')return {scene:structuredClone(baseScene),versionId:draftID,screenVersion:1}
    if(path===`/screens/${otherID}/draft`&&method==='GET')return {scene:structuredClone(baseScene),versionId:otherDraft,screenVersion:1}
    if(path===`/screens/${screenID}/draft`&&method==='PUT'){state.puts.push(structuredClone(body));screens[0].version++;return {versionId:draftID}}
    throw Error(`unexpected request ${method} ${path}`)
  }
  const host=new Node('root'),app=renderer.createApp(Screens)
  try {
    app.mount(host);await settle();click(nodes(host,n=>n.type==='button'&&label(n)==='编辑草稿')[0]);await settle()
    assert.equal(button(host,'撤销').props.disabled,true)
    await placeShape(host,'矩形')
    assert.match(label(host),/当前修改尚未保存/)
    assert.equal(button(host,'撤销').props.disabled,false)
    click(button(host,'撤销'));await settle()
    assert.doesNotMatch(label(host),/当前修改尚未保存/)
    assert.equal(button(host,'重做').props.disabled,false)
    click(button(host,'重做'));await settle()
    assert.match(label(host),/当前修改尚未保存/)
    click(button(host,'保存草稿'));await settle()
    assert.equal(state.puts.length,1)
    assert.equal(state.puts[0].scene.objects.length,5)
    assert.equal(button(host,'撤销').props.disabled,false,'saving the same document preserves existing undo history')
    assert.equal(state.puts[0].scene.objects.find(x=>x.id===idBad).geometry,null)
    assert.deepEqual(state.puts[0].scene.objects.find(x=>x.id===idStyle).style,[])
    await placeShape(host,'矩形');click(button(host,'撤销'));await settle()
    assert.equal(button(host,'重做').props.disabled,false)
    await placeShape(host,'椭圆')
    assert.equal(button(host,'重做').props.disabled,true,'a new edit clears redo history')
    click(button(host,'撤销'));await settle()
    assert.equal(button(host,'重做').props.disabled,false)
    click(nodes(host,n=>n.type==='button'&&label(n)==='编辑草稿')[1]);await settle()
    assert.equal(button(host,'撤销').props.disabled,true,'history must not cross to the second screen')
    assert.equal(button(host,'重做').props.disabled,true,'redo must not cross to the second screen')
    globalThis.__editorTestDraw.shapes[0].handlers.down();await settle()
    let field=input(host,`${idA}:width`);field.value='30';capture(host,field);field.props.onChange({target:field});await settle()
    click(button(host,'撤销'));await settle();assert.equal(globalThis.__editorTestDraw.shapes[0].width,20,'undo restores a property')
    click(button(host,'重做'));await settle();assert.equal(globalThis.__editorTestDraw.shapes[0].width,30,'redo reapplies a property')
    const dragged=globalThis.__editorTestDraw.shapes[0];dragged.x=55;dragged.handlers.end();await settle()
    click(button(host,'撤销'));await settle();assert.equal(globalThis.__editorTestDraw.shapes[0].x,10,'undo restores a drag')
    for(let i=0;i<22;i++){await placeShape(host,'矩形')}
    assert.match(label(host),/撤销历史已达到容量上限/)
    let count=0
    while(!button(host,'撤销').props.disabled&&count<30){click(button(host,'撤销'));await settle();count++}
    assert.equal(count,20,'only the most recent 20 operations remain')
    assert.equal(button(host,'重做').props.disabled,false)
    globalThis.__editorTestDraw.shapes[0].handlers.down();await settle()
    const width=input(host,`${idA}:width`),originalWidth=String(width.value);width.value='0';capture(host,width);width.props.onChange({target:width});await settle()
    assert.equal(button(host,'撤销').props.disabled,true)
    assert.equal(button(host,'重做').props.disabled,true,'pending invalid input blocks both history actions')
    width.value=originalWidth;width.props.onBlur({target:width});await settle()
    assert.equal(button(host,'重做').props.disabled,false)
  } finally {app.unmount();delete globalThis.__editorTestRouter;delete globalThis.__editorTestRequest;delete globalThis.__editorTestDraw;delete globalThis.confirm;delete globalThis.window;delete globalThis.document;delete globalThis.HTMLInputElement}
})

test('large scenes retain compact undo commands without copying the full scene snapshot',async()=>{
  globalThis.HTMLInputElement=Input
  globalThis.window={addEventListener(){},removeEventListener(){}}
  globalThis.document={activeElement:null}
  const state={version:1,puts:[],scene:{...structuredClone(baseScene),compat:{payload:'x'.repeat(4_000_010)}}}
  const screen=()=>({id:screenID,name:'large',slug:'large',mode:'editable',version:state.version,draftVersionId:draftID,publishedVersionId:''})
  globalThis.confirm=()=>true
  globalThis.__editorTestRouter={beforeEach(){return()=>{}}}
  globalThis.__editorTestRequest=async(path,method='GET',body)=>{
    if(path==='/screens'||path.startsWith('/screens?'))return {items:[screen()],total:1,page:1,pageSize:200}
    if(path===`/screens/${screenID}`)return screen()
    if(path==='/imports')return {items:[]}
    if(path===`/screens/${screenID}/draft`&&method==='GET')return {scene:structuredClone(state.scene),versionId:draftID,screenVersion:state.version}
    if(path===`/screens/${screenID}/draft`&&method==='PUT'){state.puts.push(body);state.version++;return {versionId:draftID}}
    throw Error(`unexpected request ${method} ${path}`)
  }
  const host=new Node('root'),app=renderer.createApp(Screens)
  try {
    app.mount(host);await settle();click(button(host,'编辑草稿'));await settle()
    await placeShape(host,'矩形')
    assert.equal(button(host,'撤销').props.disabled,false,'单个图元命令应远小于完整 4MB 场景')
    assert.doesNotMatch(label(host),/画面超过撤销历史容量/)
    click(button(host,'撤销'));await settle()
    assert.equal(globalThis.__editorTestDraw.shapes.filter(shape=>shape.name).length,2,'撤销后仅显示两个结构有效的图元')
    click(button(host,'重做'));await settle()
    assert.equal(globalThis.__editorTestDraw.shapes.filter(shape=>shape.name).length,3,'重做后显示新增图元，损坏图元留在文档中')
    click(button(host,'保存草稿'));await settle()
    assert.equal(state.puts.length,1)
    assert.equal(state.puts[0].scene.compat.payload.length,4_000_010)
    assert.deepEqual(state.puts[0].scene.objects.slice(0,4),baseScene.objects)
    assert.equal(state.puts[0].scene.objects.length,5)
  } finally {app.unmount();delete globalThis.__editorTestRouter;delete globalThis.__editorTestRequest;delete globalThis.__editorTestDraw;delete globalThis.confirm;delete globalThis.window;delete globalThis.document;delete globalThis.HTMLInputElement}
})

async function openScene(scene,bindingReply){
  globalThis.HTMLInputElement=Input
  globalThis.window={addEventListener(){},removeEventListener(){}}
  globalThis.document={activeElement:null}
  globalThis.confirm=()=>true
  globalThis.__editorTestRouter={beforeEach(){return()=>{}}}
  const state={version:1,puts:[]}
  const screen=()=>({id:screenID,name:'test',slug:'test',mode:'editable',version:state.version,draftVersionId:draftID,publishedVersionId:''})
  globalThis.__editorTestRequest=async(path,method='GET',body)=>{
    if(path==='/screens'||path.startsWith('/screens?'))return {items:[screen()],total:1,page:1,pageSize:200}
    if(path===`/screens/${screenID}`)return screen()
    if(path==='/imports')return {items:[]}
    if(path==='/points?page=1&pageSize=100&q=')return {items:[{id:'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee',name:'开关',code:'switch',type:'bool',connectionId:'c',archived:false}],total:1,page:1,pageSize:100}
    if(path===`/screens/${screenID}/bindings`&&method==='POST'&&bindingReply)return bindingReply(body)
    if(path===`/screens/${screenID}/draft`&&method==='GET')return {scene:structuredClone(scene),versionId:draftID,screenVersion:state.version}
    if(path===`/screens/${screenID}/draft`&&method==='PUT'){state.puts.push(structuredClone(body));state.version++;return {versionId:draftID}}
    throw Error(`unexpected request ${method} ${path}`)
  }
  const host=new Node('root'),app=renderer.createApp(Screens)
  app.mount(host);await settle();click(button(host,'编辑草稿'));await settle()
  return {host,state,close(){app.unmount();delete globalThis.__editorTestRouter;delete globalThis.__editorTestRequest;delete globalThis.__editorTestDraw;delete globalThis.confirm;delete globalThis.window;delete globalThis.document;delete globalThis.HTMLInputElement}}
}

test('manual JSON synchronization starts a fresh history and saves the synchronized scene',async()=>{
  const {host,state,close}=await openScene(baseScene)
  try{
    await placeShape(host,'矩形');click(button(host,'撤销'));await settle()
    assert.equal(button(host,'重做').props.disabled,false)
    click(button(host,'高级 JSON'));await settle()
    const textarea=nodes(host,n=>n.type==='textarea')[0]
    const edited=structuredClone(baseScene);edited.canvas.width=500
    textarea.value=JSON.stringify(edited,null,2)
    for(const listener of textarea.listeners.input||[])listener({target:textarea})
    if(typeof textarea.props.onInput==='function')textarea.props.onInput({target:textarea})
    await settle()
    assert.match(label(host),/JSON 已修改/)
    click(button(host,'更新静态预览'));await settle()
    assert.equal(button(host,'撤销').props.disabled,true)
    assert.equal(button(host,'重做').props.disabled,true)
    assert.match(label(host),/当前修改尚未保存/)
    await placeShape(host,'矩形');click(button(host,'撤销'));await settle()
    click(button(host,'保存草稿'));await settle()
    assert.equal(state.puts.length,1)
    assert.equal(state.puts[0].scene.canvas.width,500)
    assert.equal(state.puts[0].scene.objects.length,baseScene.objects.length)
  }finally{close()}
})

test('manual binding cannot use a stale preview after JSON is reverted',async()=>{
  const {host,close}=await openScene(baseScene)
  try{
    const objectSelect=()=>bindingSelect(host,'图元')
    assert.equal(objectSelect().props.disabled,false)
    click(button(host,'高级 JSON'));await settle()
    const textarea=nodes(host,n=>n.type==='textarea')[0],saved=textarea.value,edited=structuredClone(baseScene)
    edited.objects[0].id='changed-preview-object'
    const inputJSON=value=>{textarea.value=value;for(const listener of textarea.listeners.input||[])listener({target:textarea});if(typeof textarea.props.onInput==='function')textarea.props.onInput({target:textarea})}
    inputJSON(JSON.stringify(edited,null,2));await settle();click(button(host,'更新静态预览'));await settle()
    inputJSON(saved);await settle()
    assert.equal(objectSelect().props.disabled,true,'the previous preview is not the saved scene')
    click(button(host,'更新静态预览'));await settle()
    assert.equal(objectSelect().props.disabled,false,'binding is available after the saved scene is synchronized')
  }finally{close()}
})

test('invalid manual binding response marks the draft uncertain without losing edits',async()=>{
  let submitted
  const {host,close}=await openScene(baseScene,body=>{submitted=body;return {screenId:screenID,versionId:'invalid',screenVersion:2}})
  try{
    const selectFor=name=>bindingSelect(host,name)
    const choose=(select,value)=>{for(const option of select.options)option.selected=option.value===value;for(const listener of select.listeners.change||[])listener({target:select})}
    assert.ok(selectFor('测点').options.some(option=>option.value==='eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee'),'active point was loaded')
    choose(selectFor('图元'),idA);choose(selectFor('测点'),'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee');await settle()
    click(button(host,'高级 JSON'));await settle()
    const textarea=nodes(host,n=>n.type==='textarea')[0],before=textarea.value
    assert.equal(button(host,'确认添加绑定').props.disabled,false,'the selected point is eligible for binding')
    click(button(host,'确认添加绑定'));await settle()
    assert.ok(submitted,'the binding request was sent');assert.equal(submitted.objectId,idA);assert.equal(submitted.expectedVersion,1);assert.equal(submitted.pointId,'eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee')
    assert.equal(textarea.value,before)
    assert.match(label(host),/绑定结果需要核对/)
    assert.match(label(host),/结果可能已提交/)
    assert.equal(button(host,'保存草稿').props.disabled,true)
  }finally{close()}
})

function sizedScene(length){
  const scene={...structuredClone(baseScene),compat:{payload:''}}
  const fill=length-JSON.stringify(scene).length
  assert.ok(fill>0)
  scene.compat.payload='x'.repeat(fill)
  assert.equal(JSON.stringify(scene).length,length)
  return scene
}

test('compact commands preserve earlier undo and redo across a large document',async()=>{
  const {host,close}=await openScene(sizedScene(1_999_800))
  try{
    await placeShape(host,'矩形');await placeShape(host,'矩形')
    assert.equal(button(host,'撤销').props.disabled,false)
    assert.doesNotMatch(label(host),/撤销历史已达到容量上限/)
    click(button(host,'撤销'));await settle()
    assert.doesNotMatch(label(host),/撤销历史已达到容量上限/)
    assert.equal(button(host,'撤销').props.disabled,false,'the earlier command still fits')
    assert.equal(button(host,'重做').props.disabled,false)
    click(button(host,'重做'));await settle()
    click(button(host,'高级 JSON'));await settle()
    const textarea=nodes(host,n=>n.type==='textarea')[0]
    assert.equal(JSON.parse(textarea.value).objects.length,baseScene.objects.length+2)
  }finally{close()}
})

test('unchanged payload does not consume the command history budget',async()=>{
  const {host,state,close}=await openScene(sizedScene(3_999_950))
  try{
    await placeShape(host,'矩形')
    assert.equal(button(host,'撤销').props.disabled,false)
    click(button(host,'撤销'));await settle()
    assert.doesNotMatch(label(host),/画面超过撤销历史容量/)
    assert.equal(button(host,'重做').props.disabled,false)
    click(button(host,'保存草稿'));await settle()
    assert.equal(state.puts[0].scene.objects.length,baseScene.objects.length)
    assert.equal(JSON.stringify(state.puts[0].scene).length,3_999_950)
  }finally{close()}
})

async function placeShape(host,tool){
  click(button(host,tool));await settle()
  const canvas=nodes(host,n=>n.props?.['aria-label']==='组态画布')[0]
  canvas.props.onKeydown({target:canvas,currentTarget:canvas,key:'Enter',preventDefault(){}})
  await settle()
}

test('editor ZIP import creates a new tab and never sends the active draft as a target',async()=>{
 const folderId='5'.repeat(32)
 const current={id:screenID,name:'tes',folderId,slug:'tes',version:10,mode:'editable',draftVersionId:draftID,publishedVersionId:'6'.repeat(32)}
 const created={...current,id:'3'.repeat(32),name:'ESP控制间空调',slug:'esp',version:1,draftVersionId:'4'.repeat(32),publishedVersionId:''}
 const screens=[current],routes=[],uploads=[],writes=[]
 globalThis.window={addEventListener(){},removeEventListener(){}}
 globalThis.document={activeElement:null}
 globalThis.HTMLInputElement=Input
 globalThis.__editorTestRouter={beforeEach(){return()=>{}},replace(path){routes.push(path)}}
 globalThis.__editorTestUpload=async(path,body)=>{uploads.push({path,body});return {id:'new-drawing'}}
 globalThis.__editorTestRequest=async(path,method='GET')=>{
  if(method!=='GET')writes.push(path)
  if(path==='/screens/folders')return {items:[{id:folderId,name:'工艺'}]}
  if(path.startsWith('/screens?'))return {items:[...screens],total:screens.length,page:1,pageSize:200}
  if(path==='/import-tasks/new-drawing'){
   screens.push(created)
   return {status:'completed',result:{created:1,failed:0,results:[{status:'committed',screenId:created.id,name:created.name}]}}
  }
  for(const s of screens){
   if(path==='/screens/'+s.id)return s
   if(path==='/screens/'+s.id+'/draft')return {scene:structuredClone(baseScene),versionId:s.draftVersionId,screenVersion:s.version}
  }
  throw Error('unexpected '+path)
 }
 const host=new Node('root'),app=renderer.createApp(Screens,{section:'editor',screenId:screenID})
 try{
  app.mount(host);await settle();await settle()
  const picker=nodes(host,n=>n.type==='input'&&n.props.type==='file'&&n.props.multiple!=null)[0]
  assert.ok(picker)
  picker.click=()=>picker.props.onChange({target:{files:[new File(['fixture'],'ESP控制间空调.zip')]}})
  click(button(host,'导入'));await settle()
  const dialog=nodes(host,n=>n.props['aria-label']==='导入图纸')[0]
  assert.ok(dialog)
  assert.doesNotMatch(label(dialog),/替换当前草稿|当前图纸/)
  assert.ok(button(dialog,'新建图纸'))
  nodes(dialog,n=>n.type==='form')[0].props.onSubmit({preventDefault(){}})
  await new Promise(resolve=>setTimeout(resolve,550));await settle()
  assert.equal(uploads.length,1)
  const {path,body}=uploads[0]
  assert.equal(path,'/screens/import-batch')
  assert.equal(body.get('folderId'),folderId)
  assert.equal(body.get('conflict'),'rename')
  assert.equal(body.get('files').name,'ESP控制间空调.zip')
  assert.equal(body.has('replace'),false)
  assert.deepEqual(writes,[])
  assert.equal(routes.at(-1),'/screens/'+created.id+'/edit')
  assert.match(label(host),/tes/)
  assert.match(label(host),/已新建图纸「ESP控制间空调」/)
 }finally{
  app.unmount()
  for(const key of ['__editorTestRouter','__editorTestRequest','__editorTestUpload','__editorTestDraw','window','document','HTMLInputElement'])delete globalThis[key]
 }
})

test('thumbnail size, scroll and preview framing survive switching drawings',async()=>{
 const screens=['tes','DCS_COMMON'].map((name,index)=>({name,id:String(index+1).repeat(32),slug:name,mode:'editable',version:1,draftVersionId:String(index+4).repeat(32)}))
 globalThis.window={addEventListener(){},removeEventListener(){}}
 globalThis.document={activeElement:null}
 globalThis.HTMLInputElement=Input
 globalThis.__editorTestRouter={beforeEach(){return()=>{}},replace(){}}
 globalThis.__editorTestRequest=async path=>{
  if(path==='/screens/folders')return {items:[]}
  if(path.startsWith('/screens?'))return {items:screens,total:2,page:1,pageSize:200}
  for(const s of screens){
   if(path==='/screens/'+s.id)return s
   if(path==='/screens/'+s.id+'/draft')return {scene:structuredClone(baseScene),versionId:s.draftVersionId,screenVersion:1}
  }
  throw Error('unexpected '+path)
 }
 const host=new Node('root'),app=renderer.createApp(Screens,{section:'editor',screenId:screens[0].id})
 const byLabel=text=>nodes(host,n=>n.props['aria-label']===text)[0]
 try{
  app.mount(host);await settle();await settle()
  const slider=byLabel('缩略图大小')
  slider.value='112'
  for(const listener of slider.listeners.input)listener({target:slider})
  await nextTick()
  byLabel('画面缩略图').scrollTop=127
  for(const name of ['DCS_COMMON','tes']){
   click(byLabel('打开画面：'+name))
   await settle();await settle()
   assert.equal(Number(byLabel('缩略图大小').value),112)
   assert.equal(byLabel('画面缩略图').scrollTop,127)
   assert.equal(byLabel('当前画面缩略图').props.preserveAspectRatio,'xMidYMid meet')
   assert.equal(byLabel('当前画面缩略图').parent.parent.parent.props.title,name)
  }
 }finally{
  app.unmount()
  for(const key of ['__editorTestRouter','__editorTestRequest','__editorTestDraw','window','document','HTMLInputElement'])delete globalThis[key]
 }
})

test('plane translation preserves the metadata used by list rows', async()=>{
 const {onlyRowNeutralTranslations}=await import('../src/features/screens/editor/editorHistory')
 const before={id:'p',type:'rect',transform:[1,0,0,1,10,20],style:{fill:'#663399'}}
 const check=after=>onlyRowNeutralTranslations([{id:'p',before:JSON.stringify(before),after:JSON.stringify(after)}])
 assert.equal(check({...before,transform:[1,0,0,1,20,25]}),true)
 assert.equal(check({...before,transform:[2,0,0,1,20,25]}),false)
 assert.equal(check({...before,layerId:'other',transform:[1,0,0,1,20,25]}),false)
 assert.equal(check({...before,transform:[1,0,0,1,10000001,25]}),false)
})
