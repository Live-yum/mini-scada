import {readFileSync} from 'node:fs'
import {resolve} from 'node:path'
import {fileURLToPath, pathToFileURL} from 'node:url'
import {spawnSync} from 'node:child_process'

const web=fileURLToPath(new URL('..',import.meta.url))
const read=file=>JSON.parse(readFileSync(resolve(web,file),'utf8'))
const stable=/^(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)$/
const member=/(?:^|\/)node_modules\/(leafer-ui|@leafer(?:-ui|-in)?\/[^/]+)$/

// Leafer's engine and UI modules share one release; mixing incompatible
// copies can silently split the renderer, event registry and constructors.
export function checkLeafer(manifest,lock,installed){
 const version=manifest.dependencies?.['leafer-ui']
 if(typeof version!=='string'||!stable.test(version)||lock.packages?.['']?.dependencies?.['leafer-ui']!==version)
  throw Error('leafer-ui must be an exact stable version in both manifests')
 const found=new Set()
 for(const [path,entry] of Object.entries(lock.packages)){
  const match=member.exec(path)
  if(!match)continue
  const name=match[1]
  if(path!=='node_modules/'+name||found.has(name)||entry.version!==version||!entry.integrity?.startsWith('sha512-'))
   throw Error('Unexpected Leafer module in lockfile: '+path)
  if(installed){
   const actual=installed(path+'/package.json')
   if(actual.name!==name||actual.version!==version)throw Error('Stale Leafer installation: '+path+'; run npm ci')
  }
  found.add(name)
 }
 for(const name of ['leafer-ui','@leafer/core','@leafer-ui/core','@leafer/renderer','@leafer/watcher']){
  if(!found.has(name))throw Error('Missing Leafer module: '+name)
 }
 return {version,modules:found.size}
}

export function refreshTarget(current,tag){
 if(typeof tag!=='string'||!stable.test(tag)||!stable.test(current))throw Error('Expected a stable numeric Leafer release')
 const a=current.split('.').map(Number),b=tag.split('.').map(Number)
 const i=a.findIndex((n,i)=>n!==b[i])
 if(i<0)return null
 if(b[i]<a[i])throw Error('Refusing Leafer downgrade')
 return tag
}

if(process.argv[1]&&pathToFileURL(resolve(process.argv[1])).href===import.meta.url){
 const verify=()=>checkLeafer(read('package.json'),read('package-lock.json'),read)
 let current=verify()
 if(process.argv.includes('--latest')||process.argv.includes('--refresh')){
  // Never run a shell or interpolate registry text as an argument list.
  const npm=process.env.npm_execpath
  if(!npm)throw Error('Run with npm run check:leafer or npm run build:latest')
  const run=(args,options)=>spawnSync(process.execPath,[npm,...args],{cwd:web,encoding:'utf8',...options})
  const registry='--registry=https://registry.npmjs.org'
  const lookup=run(['view','leafer-ui@latest','version','--json',registry,'--prefer-online','--fetch-retries=0','--fetch-timeout=6000'],{timeout:10000})
  if(lookup.status!==0)console.warn('Leafer latest unavailable; using checked lock '+current.version)
  else{
   const target=refreshTarget(current.version,JSON.parse(lookup.stdout))
   if(target&&process.argv.includes('--refresh')){
    const updated=run(['install','--save-exact','--ignore-scripts','--no-audit','--no-fund',registry,'leafer-ui@'+target],{stdio:'inherit'})
    if(updated.status!==0)throw Error('Leafer refresh failed; review manifests before rebuilding')
    current=verify()
    if(current.version!==target)throw Error('Leafer refresh did not install requested version')
   }else if(target)console.warn('Leafer '+target+' is available. Use npm run build:latest on a review branch.')
   else console.log('Leafer: npm latest matches lock')
  }
 }
 console.log('Leafer '+current.version+': '+current.modules+' synchronized modules')
}
