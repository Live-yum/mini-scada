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
    export const Run = undefined; export class Leafer { constructor(){this.shapes=[];globalThis.__editorTestDraw=this} add(s){this.shapes.push(s)} remove(s){const i=this.shapes.indexOf(s);if(i>=0)this.shapes.splice(i,1)} destroy(){} }
    class Shape { constructor(p){Object.assign(this,p);this.handlers={}} on(k,f){this.handlers[k]=f} }
    export class Rect extends Shape {} export class Ellipse extends Shape {} export class Text extends Shape {} export class Image extends Shape {} export class Line extends Shape {} export class Group extends Shape { children=[];add(child){this.children.push(child)} }
    export const PointerEvent={DOWN:'down'}, DragEvent={END:'end'}
  `,
  'vue-router': `export function useRouter(){return globalThis.__editorTestRouter}`,
  'test-api': `export function request(...args){return globalThis.__editorTestRequest(...args)} export function upload(){throw Error('unexpected upload')}`,
  'test-stub': `export default {render(){return null}}`,
}
const result = await build({
  entryPoints:[resolve(root,'src/features/screens/pages/Screens.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',
  plugins:[elementPlusStub,{name:'editor-test',setup(b){
    b.onResolve({filter:/^(leafer-ui|vue-router)$/},args=>({path:args.path,namespace:'test-virtual'}))
    b.onResolve({filter:/^(?:\.\.\/)+(?:shared\/)?api\/client$/},()=>({path:'test-api',namespace:'test-virtual'}))
    b.onResolve({filter:/(?:ScenePreview|ScreenVersions|SceneJsonEditor|TransformEditor)\.vue$/},()=>({path:'test-stub',namespace:'test-virtual'}))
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
let modalTarget
const renderer=createRenderer({
  querySelector(selector){return selector==='body'?modalTarget:undefined},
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
function input(root,key){return nodes(root,n=>n.type==='input'&&n.dataset.editorKey===key)[0]}
function capture(root,target){const n=nodes(root,x=>typeof x.props.onInputCapture==='function')[0];assert.ok(n);n.props.onInputCapture({target})}

const idA='aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',idB='bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',idBad='cccccccccccccccccccccccccccccccc',idStyle='dddddddddddddddddddddddddddddddd'
const screenID='11111111111111111111111111111111',draftID='22222222222222222222222222222222'
const shape=(id,x)=>({id,type:'rect',layerId:'main',z:0,transform:[1,0,0,1,x,30],geometry:{width:20,height:10},style:{fill:'#ffffff'},bindings:[],actions:[]})
const baseScene={schemaVersion:1,mode:'editable',canvas:{width:320,height:240},layers:[{id:'main'}],assets:[],objects:[shape(idA,10),shape(idB,50),{...shape(idBad,90),geometry:null},{...shape(idStyle,130),style:[]}]}

test('navigation edits mark the actual screen draft dirty before publishing',async()=>{
  const target='33333333333333333333333333333333',state={guard:null,puts:0}
  const source={id:screenID,name:'source',slug:'source',mode:'editable',version:1,draftVersionId:draftID,publishedVersionId:''}
  const destination={id:target,name:'destination',slug:'destination',mode:'editable',version:1,draftVersionId:draftID,publishedVersionId:draftID}
  globalThis.confirm=()=>false
  globalThis.__editorTestRouter={beforeEach(fn){state.guard=fn;return()=>{state.guard=null}}}
  globalThis.__editorTestRequest=async(path,method='GET')=>{
    if(path==='/screens'||path.startsWith('/screens?'))return {items:[source,destination],total:2,page:1,pageSize:200}
    if(path===`/screens/${screenID}`)return source
    if(path===`/screens/${target}`)return destination
    if(path==='/imports')return {items:[]}
    if(path.startsWith('/points?'))return {items:[],total:0}
    if(path===`/screens/${screenID}/draft`&&method==='GET')return {scene:structuredClone(baseScene),versionId:draftID,screenVersion:1}
    if(method==='PUT'){state.puts++;return {}}
    throw Error(`unexpected request ${method} ${path}`)
  }
  const host=new Node('root'),app=renderer.createApp(Screens)
  const choose=(select,value)=>{for(const option of select.options)option.selected=option.value===value;for(const handler of select.listeners.change||[])handler({target:select})}
  try{
    app.mount(host);await settle();click(button(host,'编辑草稿'));await settle()
    modalTarget=new Node('body')
    globalThis.__editorTestDraw.shapes[0].handlers.down();await settle()
    click(button(host,'交互'));await settle()
    click(button(host,'配置画面跳转'));await settle()
    const dialog=nodes(modalTarget,n=>n.type==='dialog'&&n.props['aria-label']==='画面配置')[0]
    assert.ok(dialog,'the single configuration dialog is teleported into the renderer body')
    const sourceSelect=nodes(dialog,n=>n.type==='select'&&n.options.some(o=>o.value===idA))[0]
    const targetSelect=nodes(dialog,n=>n.type==='select'&&n.options.some(o=>o.value===target))[0]
    assert.ok(sourceSelect);assert.ok(targetSelect);choose(sourceSelect,idA);await settle();choose(targetSelect,target);await settle()
    assert.doesNotMatch(label(sourceSelect),new RegExp(idA),'object dropdown hides the internal ID')
    click(button(dialog,'添加跳转'));await settle()
    click(button(dialog,'完成'));await settle()
    assert.equal(nodes(modalTarget,n=>n.type==='dialog').length,0)
    click(button(host,'高级 JSON'));await settle()
    const json=nodes(host,n=>n.type==='textarea'&&n.props['aria-label']==='Scene JSON')[0]
    assert.deepEqual(JSON.parse(json.value).objects[0].actions,[{type:'navigate',trigger:'click',targetScreenId:target}])
    assert.equal(button(host,'发布草稿').props.disabled,true)
    assert.equal(state.guard({fullPath:'/other'},{fullPath:'/screens'}),false)
    assert.equal(state.puts,0,'editing remains local until the user saves')
  }finally{app.unmount();modalTarget=undefined;delete globalThis.__editorTestRequest;delete globalThis.__editorTestRouter;delete globalThis.confirm}
})

test('pending inputs, object changes and navigation use the production editor',async()=>{
  const state={version:1,scene:structuredClone(baseScene),puts:[],guard:null,confirmResult:false}
  const screen=()=>({id:screenID,name:'test',slug:'test',mode:'editable',version:state.version,draftVersionId:draftID,publishedVersionId:''})
  globalThis.confirm=()=>state.confirmResult
  globalThis.__editorTestRouter={beforeEach(fn){state.guard=fn;return()=>{state.guard=null}}}
  globalThis.__editorTestRequest=async(path,method='GET',body)=>{
    if(path==='/screens'||path.startsWith('/screens?'))return {items:[screen()],total:1,page:1,pageSize:200}
    if(path===`/screens/${screenID}`)return screen()
    if(path==='/imports')return {items:[]}
    if(path===`/screens/${screenID}/draft`&&method==='GET')return {scene:structuredClone(state.scene),versionId:draftID,screenVersion:state.version}
    if(path===`/screens/${screenID}/draft`&&method==='PUT'){state.puts.push(structuredClone(body));state.scene=structuredClone(body.scene);state.version++;return {versionId:draftID}}
    throw Error(`unexpected request ${method} ${path}`)
  }
  const host=new Node('root'),app=renderer.createApp(Screens)
  try {
    app.mount(host);await settle();click(button(host,'编辑草稿'));await settle()
    assert.equal(globalThis.__editorTestDraw.shapes.length,2,'invalid geometry/style objects are not editable')
    assert.match(label(host),/2 个占位图元/)
    globalThis.__editorTestDraw.shapes[0].handlers.down();await settle()
    const width=input(host,`${idA}:width`);assert.ok(width);width.value='0';capture(host,width);width.props.onChange({target:width});await settle()
    assert.match(label(host),/宽高必须大于零/)
    assert.doesNotMatch(label(host),/图元属性输入尚未应用；请完成有效输入/,'invalid input only shows the specific field error')
    assert.equal(state.guard({fullPath:'/other'},{fullPath:'/screens'}),false,'pending invalid input prevents navigation when confirmation is declined')
    state.confirmResult=true;assert.equal(state.guard({fullPath:'/other'},{fullPath:'/screens'}),true,'explicit confirmation allows navigation')
    state.confirmResult=false
    click(button(host,'删除图元'));await settle();assert.match(label(host),/请先修正尚未应用的图元属性/)
    click(button(host,'保存草稿'));await settle();assert.equal(state.puts.length,0,'invalid pending input prevents saving')
    width.value='';width.props.onBlur({target:width});await settle()
    assert.match(label(host),/数值不能为空/,'invalid blur is not silently applied')
    assert.equal(state.guard({fullPath:'/other'},{fullPath:'/screens'}),false)

    globalThis.__editorTestDraw.shapes[1].handlers.down();await settle()
    assert.ok(input(host,`${idA}:width`),'selection remains on A while input is pending')
    assert.equal(input(host,`${idB}:width`),undefined)
    width.value='20';width.props.onBlur({target:width});await settle()
    assert.doesNotMatch(label(host),/图元属性输入尚未应用；请完成有效输入/,'blur revalidates and clears a corrected input')
    // A delayed change event from the old input is bound to A, even after B is selected.
    globalThis.__editorTestDraw.shapes[1].handlers.down();await settle()
    assert.ok(input(host,`${idB}:width`))
    width.value='42';width.props.onChange({target:width});await settle()
    click(button(host,'保存草稿'));await settle();assert.equal(state.puts.length,1)
    const saved=state.puts[0].scene.objects
    assert.equal(saved.length,4,'pending deletion did not remove the shape')
    assert.equal(saved.find(x=>x.id===idA).geometry.width,42)
    assert.equal(saved.find(x=>x.id===idB).geometry.width,20,'delayed input must not modify selected object B')
    assert.equal(saved.find(x=>x.id===idBad).geometry,null)
    assert.deepEqual(saved.find(x=>x.id===idStyle).style,[])
  } finally {app.unmount();delete globalThis.__editorTestRouter;delete globalThis.__editorTestRequest;delete globalThis.__editorTestDraw;delete globalThis.confirm;delete globalThis.window;delete globalThis.document;delete globalThis.HTMLInputElement}
})
