import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,h,nextTick,ref} from 'vue'

const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const bundle=await build({entryPoints:[resolve(root,'src/features/screens/editor/components/SceneNavigationEditor.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'navigation-editor',setup(b){b.onLoad({filter:/\.vue$/},async args=>{const d=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return{contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts'}})}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Editor}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node{constructor(type){this.type=type;this.tagName=type.toUpperCase();this.children=[];this.parent=null;this.text='';this.props={};this.style={};this.value='';this.listeners={}}get options(){return this.children.filter(c=>c.type==='option')}addEventListener(k,fn){this.listeners[k]=fn}removeEventListener(){}setAttribute(){}removeAttribute(){}}
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v;if(k==='value')n.value=v}})
const settle=async()=>{for(let i=0;i<12;i++){await Promise.resolve();await nextTick()}}
const nodes=n=>[n,...n.children.flatMap(nodes)]
const button=(host,label)=>nodes(host).find(n=>n.type==='button'&&n.text===label)
function choose(node,value){for(const option of node.options)option.selected=option.value===value;node.listeners.change({target:node})}
const target='a'.repeat(32),version='b'.repeat(32),missing='c'.repeat(32)
const screens=[{id:target,name:'目标',slug:'target',publishedVersionId:version},{id:missing,name:'未发布',slug:'missing',publishedVersionId:''}]
const base={objects:[{id:'shape',type:'rect',geometry:{width:10},bindings:[{property:'visible'}],actions:[],compat:{raw:'preserved'}}]}
async function open(scene=base){const state={scene:ref(structuredClone(scene)),disabled:ref(false),screens:ref(structuredClone(screens)),changes:[]};const host=new Node('root'),app=renderer.createApp({render:()=>h(Editor,{scene:state.scene.value,screens:state.screens.value,disabled:state.disabled.value,onChange:v=>{state.changes.push(v);state.scene.value=v}})});app.mount(host);await settle();return {state,host,app}}
async function select(host){const selects=nodes(host).filter(n=>n.type==='select');choose(selects[0],'shape');await settle();choose(selects[1],target);await settle()}

test('adds and removes one navigation action in a local copy without changing unrelated data',async()=>{
 const f=await open(),original=f.state.scene.value
 try{await select(f.host);assert.equal(nodes(f.host).some(n=>n.type==='option'&&n.value===missing),false);button(f.host,'添加跳转').props.onClick();await settle();assert.deepEqual(JSON.parse(JSON.stringify(original)),base);assert.deepEqual(f.state.scene.value.objects[0].actions,[{type:'navigate',trigger:'click',targetScreenId:target}]);assert.deepEqual(f.state.scene.value.objects[0].compat,{raw:'preserved'});assert.ok(nodes(f.host).some(n=>n.text.includes('当前跳转目标：目标 · target')));button(f.host,'移除跳转').props.onClick();await settle();assert.deepEqual(f.state.scene.value,base)}finally{f.app.unmount()}
})
test('refuses to overwrite unknown or ambiguous actions and respects parent disabled state',async()=>{
 const scene={objects:[{...base.objects[0],actions:[{type:'navigate',trigger:'click',targetScreenId:target,script:'unknown'}]}]}
 const f=await open(scene)
 try{await select(f.host);assert.equal(button(f.host,'添加跳转').props.disabled,true);assert.equal(button(f.host,'移除跳转').props.disabled,true);button(f.host,'移除跳转').props.onClick();await settle();assert.equal(f.state.changes.length,0);f.state.scene.value=structuredClone(base);f.state.disabled.value=true;await settle();button(f.host,'添加跳转').props.onClick();assert.equal(f.state.changes.length,0)}finally{f.app.unmount()}
})
test('a target unpublished before the click cannot be added',async()=>{
 const f=await open()
 try{await select(f.host);f.state.screens.value=[];await settle();button(f.host,'添加跳转').props.onClick();await settle();assert.equal(f.state.changes.length,0);assert.ok(nodes(f.host).some(n=>n.text==='请选择已发布的目标画面'))}finally{f.app.unmount()}
})

test('double-click navigation occupies only its slot and removal preserves click actions',async()=>{
 const click={type:'navigate',trigger:'click',targetScreenId:target}
 const f=await open({objects:[{...base.objects[0],actions:[click]}]})
 try{
  await select(f.host);assert.equal(button(f.host,'添加跳转').props.disabled,true)
  const trigger=nodes(f.host).filter(n=>n.type==='select')[2];choose(trigger,'dblclick');await settle()
  assert.equal(button(f.host,'添加跳转').props.disabled,false)
  button(f.host,'添加跳转').props.onClick();await settle()
  assert.deepEqual(f.state.scene.value.objects[0].actions,[click,{type:'navigate',trigger:'dblclick',targetScreenId:target}])
  button(f.host,'移除跳转').props.onClick();await settle()
  assert.deepEqual(f.state.scene.value.objects[0].actions,[click])
 }finally{f.app.unmount()}
})

test('explains and preserves a non-navigation action without writing a mixed pair',async()=>{
 const click={type:'back',trigger:'click'}
 const f=await open({objects:[{...base.objects[0],actions:[click]}]})
 try{
  await select(f.host)
  choose(nodes(f.host).filter(n=>n.type==='select')[2],'dblclick');await settle()
  assert.equal(button(f.host,'添加跳转').props.disabled,true)
  assert.ok(nodes(f.host).some(n=>n.text.includes('本页暂不支持与其他动作混合配置')))
  button(f.host,'添加跳转').props.onClick();await settle()
  assert.deepEqual(f.state.scene.value.objects[0].actions,[click])
  assert.equal(f.state.changes.length,0)
 }finally{f.app.unmount()}
})
