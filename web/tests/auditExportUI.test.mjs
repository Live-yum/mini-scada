import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {readFile} from 'node:fs/promises'
import {dirname, resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {build} from 'esbuild'
import {parse, compileScript} from '@vue/compiler-sfc'
import {createRenderer, nextTick} from 'vue'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const bundle = await build({entryPoints:[resolve(root,'src/features/audit/components/AuditLog.vue')],bundle:true,write:false,format:'esm',platform:'node',external:['vue'],logLevel:'silent',plugins:[{name:'vue-test',setup(b){
  b.onLoad({filter:/\.vue$/},async args=>{const d=parse(await readFile(args.path,'utf8'),{filename:args.path}).descriptor;return {contents:compileScript(d,{id:args.path,inlineTemplate:true}).content,loader:'ts',resolveDir:dirname(args.path)}})
  b.onLoad({filter:/shared[\\/]api[\\/]client\.ts$/},async args=>({contents:(await readFile(args.path,'utf8'))+'\nglobalThis.__setAuditTestCsrf = setCsrf',loader:'ts',resolveDir:dirname(args.path)}))
}}]})
const code=bundle.outputFiles[0].text.replaceAll('from "vue"',`from ${JSON.stringify(vueModuleURL())}`)
const {default:Component}=await import(`data:text/javascript;base64,${Buffer.from(code).toString('base64')}`)
class Node { get options(){return this.children} addEventListener(name,fn){this.props[name]=fn} constructor(type){this.type=type;this.children=[];this.parent=null;this.text='';this.props={};this.style={}} }
const renderer=createRenderer({createElement:type=>new Node(type),createText(text){const n=new Node('#text');n.text=text;return n},createComment(text){const n=new Node('#comment');n.text=text;return n},setText(n,t){n.text=t},setElementText(n,t){n.text=t;n.children=[]},parentNode:n=>n.parent,nextSibling(n){if(!n.parent)return null;const a=n.parent.children;return a[a.indexOf(n)+1]||null},insert(n,p,a){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1)}n.parent=p;const i=a?p.children.indexOf(a):-1;if(i<0)p.children.push(n);else p.children.splice(i,0,n)},remove(n){if(n.parent){const i=n.parent.children.indexOf(n);if(i>=0)n.parent.children.splice(i,1);n.parent=null}},patchProp(n,k,_o,v){n.props[k]=v}})
const settle=async()=>{for(let i=0;i<12;i++){await Promise.resolve();await nextTick()}}
const nodes=(n,p)=>[n,...n.children.flatMap(c=>nodes(c,p))].filter(p)
const text=n=>[n.text,...n.children.map(text)].join(' ')
const click=(root,label)=>{const b=nodes(root,n=>n.type==='button'&&text(n).trim()===label)[0];assert.ok(b,label);b.props.onClick()}
const listResponse=()=>({ok:true,status:200,json:async()=>({data:{items:[],nextBefore:null}})})
const csvResponse=()=>({ok:true,status:200,blob:async()=>new Blob(['id,time_ms\n1,1\n'],{type:'text/csv; charset=utf-8'})})

function environment(fetch) {
  const original={fetch:globalThis.fetch,document:globalThis.document,create:URL.createObjectURL,revoke:URL.revokeObjectURL}
  const clicks=[], created=[]
  globalThis.fetch=fetch
  globalThis.document={createElement(type){assert.equal(type,'a');return {click(){clicks.push({href:this.href,download:this.download})}}}}
  URL.createObjectURL=blob=>{created.push(blob);return 'blob:test-audit'}
  URL.revokeObjectURL=()=>{}
  globalThis.__setAuditTestCsrf('test-csrf')
  const host=new Node('root'),app=renderer.createApp(Component)
  return {host,app,clicks,created,restore(){app.unmount();globalThis.fetch=original.fetch;globalThis.document=original.document;URL.createObjectURL=original.create;URL.revokeObjectURL=original.revoke}}
}

test('exports current retained records with CSRF and downloads CSV',async()=>{
  const calls=[], env=environment(async(url,options)=>{calls.push({url,options});return options.method==='GET'?listResponse():csvResponse()})
  try {
    env.app.mount(env.host);await settle();click(env.host,'导出操作记录 CSV');await settle()
    const req=calls.find(c=>c.url==='/api/v1/audit/export')
    assert.ok(req);assert.equal(req.options.method,'POST');assert.equal(req.options.headers['X-CSRF-Token'],'test-csrf');assert.deepEqual(JSON.parse(req.options.body),{})
    assert.equal(env.created.length,1);assert.deepEqual(env.clicks,[{href:'blob:test-audit',download:'audit.csv'}]);assert.match(text(env.host),/已发起操作记录下载/)
    assert.match(text(env.host),/不限于当前页/)
  } finally {env.restore()}
})

test('reports export failure without downloading',async()=>{
  const env=environment(async(_url,options)=>options.method==='GET'?listResponse():{ok:false,status:429,json:async()=>({error:{message:'已有操作记录导出任务'}})})
  try {env.app.mount(env.host);await settle();click(env.host,'导出操作记录 CSV');await settle();assert.match(text(env.host),/已有操作记录导出任务/);assert.equal(env.clicks.length,0)} finally {env.restore()}
})

test('unmount cancels pending export and ignores its late result',async()=>{
  let finish,signal
  const env=environment((_url,options)=>options.method==='GET'?Promise.resolve(listResponse()):new Promise(resolve=>{finish=resolve;signal=options.signal}))
  try {
    env.app.mount(env.host);await settle();click(env.host,'导出操作记录 CSV');await settle();assert.equal(signal.aborted,false)
    env.app.unmount();assert.equal(signal.aborted,true);finish(csvResponse());await settle();assert.equal(env.clicks.length,0);assert.equal(env.created.length,0)
  } finally {env.restore()}
})
