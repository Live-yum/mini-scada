import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname,resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse,compileScript} from '@vue/compiler-sfc'
import {createRenderer,nextTick} from 'vue'

// B13：直接挂载 RecordEditor.vue，只把 ./api 替换为可控桩，
// 覆盖“保存返回 COLLECTOR_ERROR（已落库未应用）→ 重试应用”的前端状态机。
const root=resolve(dirname(fileURLToPath(import.meta.url)),'..')
const bundle=await build({entryPoints:[resolve(root,'src/features/points/components/RecordEditor.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'collector-resync-ui',setup(b){
 b.onResolve({filter:/^(?:\.\.\/){3}shared\/api\/client$/},()=>({path:'api',namespace:'stub'}))
 b.onLoad({filter:/.*/,namespace:'stub'},()=>({contents:'export class ApiError extends Error{constructor(message,code,details,status){super(message);this.name="ApiError";this.code=code;this.details=details;this.status=status}}\nexport function request(...args){return globalThis.__collectorResyncRequest(...args)}\nglobalThis.__collectorResyncApiError=ApiError',loader:'js'}))
 b.onLoad({filter:/\.vue$/},async args=>{const d=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return {contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(args.path)}})
}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:RecordEditor}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
const ApiError=globalThis.__collectorResyncApiError

class Node{constructor(type){this.type=type;this.children=[];this.parent=null;this.text='';this.props={};this.style={};this.value='';this.listeners={}}addEventListener(k,fn){(this.listeners[k]??=[]).push(fn)}removeEventListener(){}setAttribute(){}removeAttribute(){}}
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v},insertStaticContent(content,parent,anchor){const n=new Node('#static');n.text=content;n.parent=parent;const i=anchor?parent.children.indexOf(anchor):-1;if(i<0)parent.children.push(n);else parent.children.splice(i,0,n);return [n,n]}})
const nodes=(n,p)=>[n,...n.children.flatMap(c=>nodes(c,p))].filter(p)
const text=n=>[n.text,...n.children.map(text)].join(' ')
const settle=async()=>{for(let i=0;i<24;i++){await Promise.resolve();await nextTick()}}

const connectionId='a'.repeat(32)
const connection=()=>({id:connectionId,name:'演示连接',protocol:'simulator',enabled:true,state:'connected',description:'',version:3,options:{}})
const collectorError=()=>new ApiError('配置已保存，但采集器同步失败','COLLECTOR_ERROR',[{field:'collector',reason:'sync_failed'}],500)
function button(host,label){return nodes(host,n=>n.type==='button'&&text(n).trim()===label)[0]}
function click(host,label){const found=button(host,label);assert.ok(found,`应出现按钮：${label}`);found.props.onClick();return found}
async function submit(host){const form=nodes(host,n=>n.type==='form')[0];assert.ok(form,'应渲染编辑表单');await form.props.onSubmit({preventDefault(){}});await settle()}
function mountEditor(request){
 globalThis.__collectorResyncRequest=request
 const host=new Node('root')
 const app=renderer.createApp(RecordEditor,{kind:'connections',id:connectionId})
 app.mount(host)
 return {host,app,close(){app.unmount();delete globalThis.__collectorResyncRequest}}
}

test('保存返回 COLLECTOR_ERROR 时提示已保存未应用，重试应用成功后刷新版本且不重发 PATCH',async()=>{
 const calls=[]
 const env=mountEditor(async(path,method)=>{
  calls.push({path,method:method||'GET'})
  if(method==='PATCH')throw collectorError()
  if(method==='POST')return {applied:true}
  if(!method)return connection()
  throw Error('unexpected '+method+' '+path)
 })
 try{
  await settle()
  assert.equal(calls.filter(c=>c.method==='GET').length,1,'挂载后应加载一次详情')
  await submit(env.host)
  assert.match(text(env.host),/配置已保存，?但采集器尚未应用/)
  assert.match(text(env.host),/collector：同步失败/)
  assert.ok(button(env.host,'重试应用'),'应出现重试应用按钮')
  assert.equal(calls.filter(c=>c.method==='PATCH').length,1)
  // needsReload 语义：再次提交表单不得重复 PATCH，避免重复写配置/版本冲突。
  await submit(env.host)
  assert.equal(calls.filter(c=>c.method==='PATCH').length,1)
  const loadsBefore=calls.filter(c=>c.method==='GET').length
  click(env.host,'重试应用');await settle()
  assert.deepEqual(calls.filter(c=>c.method==='POST').map(c=>c.path),['/system/collector/resync'])
  assert.equal(calls.filter(c=>c.method==='GET').length,loadsBefore+1,'成功后应 reload 刷新版本')
  assert.equal(calls.filter(c=>c.method==='PATCH').length,1,'重试应用不得重发 PATCH')
  assert.match(text(env.host),/采集器已重新应用/)
  assert.equal(button(env.host,'重试应用'),undefined,'应用成功后不再显示重试按钮')
  assert.doesNotMatch(text(env.host),/配置已保存，?但采集器尚未应用/)
 }finally{env.close()}
})

test('重试应用失败时显示错误与 details，按钮可再次点击且不自动重试',async()=>{
 let resyncCount=0
 const env=mountEditor(async(path,method)=>{
  if(method==='PATCH')throw collectorError()
  if(method==='POST'){resyncCount+=1;throw new ApiError('采集器重新同步失败','COLLECTOR_ERROR',[{field:'collector',reason:'sync_failed'}],500)}
  if(!method)return connection()
  throw Error('unexpected '+method+' '+path)
 })
 try{
  await settle()
  await submit(env.host)
  click(env.host,'重试应用');await settle()
  assert.equal(resyncCount,1)
  assert.match(text(env.host),/采集器重新应用失败/)
  assert.match(text(env.host),/collector：同步失败/)
  assert.match(text(env.host),/配置已保存，?但采集器尚未应用/)
  assert.ok(button(env.host,'重试应用'),'失败后按钮仍应存在')
  await settle()
  assert.equal(resyncCount,1,'不得自动重试')
  click(env.host,'重试应用');await settle()
  assert.equal(resyncCount,2,'用户可再次点击')
  assert.ok(button(env.host,'重试应用'))
 }finally{env.close()}
})

test('非 COLLECTOR_ERROR 的保存错误保持原有提示且不出现重试应用按钮',async()=>{
 const calls=[]
 const env=mountEditor(async(path,method)=>{
  calls.push({path,method:method||'GET'})
  if(method==='PATCH')throw new ApiError('版本已过期','VERSION_CONFLICT',null,409)
  if(!method)return connection()
  throw Error('unexpected '+method+' '+path)
 })
 try{
  await settle()
  await submit(env.host)
  assert.match(text(env.host),/版本已过期/)
  assert.match(text(env.host),/操作结果可能已改变/)
  assert.equal(button(env.host,'重试应用'),undefined)
  assert.equal(calls.filter(c=>c.method==='POST').length,0)
 }finally{env.close()}
})
