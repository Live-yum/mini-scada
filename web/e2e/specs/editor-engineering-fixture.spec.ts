import {expect,test,type Locator} from '@playwright/test'
import {execFileSync} from 'node:child_process'
import {createHash} from 'node:crypto'
import {mkdtempSync,readFileSync,rmSync} from 'node:fs'
import {tmpdir} from 'node:os'
import {join} from 'node:path'
import {fileURLToPath} from 'node:url'
import {loadRuntime,type E2ERuntime} from '../helpers/runtime'

const csv=(pieces:unknown[])=>pieces.map(p=>'"'+String(p??'').replaceAll('"','""')+'"').join(',')
const header='connection,device,code,name,address,type,unit,aliases,scan_ms,history_mode,history_ms,deadband,scale,offset,invert,enabled,protocol_options_json'

async function api<T>(rt:E2ERuntime,path:string,method='GET',body?:unknown):Promise<T>{
 const form=body instanceof FormData
 const res=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
  ...(method==='GET'?{}:{'X-CSRF-Token':rt.csrf}),...(body===undefined||form?{}:{'Content-Type':'application/json'})},
  body:body===undefined?undefined:form?body:JSON.stringify(body)})
 const envelope=await res.json()
 if(!res.ok)throw Error(method+' '+path.split('?')[0]+': HTTP '+res.status+' '+String(envelope.error?.message??''))
 return envelope.data as T
}

function generated(){
 const root=mkdtempSync(join(tmpdir(),'mini-scada-engineering-e2e-'))
 try{
  execFileSync('go',['test','-count=1','-run','^TestEngineeringBrowserFixture$','./internal/scada'],{
   cwd:fileURLToPath(new URL('../../../',import.meta.url)),timeout:90_000,
   env:{...process.env,SCADA_ENGINEERING_FIXTURE_DIR:root}})
  const directory=join(root,'v1-layout-1'),raw=readFileSync(join(directory,'scene.json'))
  const digest=createHash('sha256').update(raw).digest('hex')
  expect(digest).toBe('1f00728f83cd2d2da80b1ab7dc39700db828958052c856b6d7adbe600fbf26e8')
  return {digest,scene:JSON.parse(raw.toString()),asset:readFileSync(join(directory,'asset.png'))}
 }finally{rmSync(root,{recursive:true,force:true})}
}

// Use the actual line and instrument inks, not an API response or DOM count.
const ink=(canvas:Locator)=>canvas.evaluate((el:HTMLCanvasElement)=>{
 const w=Math.min(el.width,1440),h=Math.min(el.height,900)
 if(!w||!h)return false
 const data=el.getContext('2d')!.getImageData(0,0,w,h).data
 let line=0,instrument=0
 for(let i=0;i<data.length;i+=4){
  if(data[i]===148&&data[i+1]===216&&data[i+2]===247&&data[i+3]===255)line++
  if(data[i]===53&&data[i+1]===122&&data[i+2]===171&&data[i+3]===255)instrument++
  if(line>=50&&instrument>=100)return true
 }
 return false
})

test('V1 工程：500组、500点、5000图元进入真实编辑器，往返保留旧坐标及发布像素',async({page,browser})=>{
 test.setTimeout(210_000)
 const rt=loadRuntime(),url=new URL(rt.baseURL)
 if(url.protocol!=='http:'||url.hostname!=='127.0.0.1'||!/\be2e\b/.test(rt.dataDir))throw Error('Loopback fixture only')
 const {scene,digest,asset}=generated(),values=[11,12,13,14]
 const label='eng-5k-'+Date.now().toString(36)
 const {id}=await api<{id:string}>(rt,'/connections','POST',{name:label,protocol:'simulator',options:{}})
 const conn='/connections/'+id
 await api(rt,conn+'/stop','POST',{})
 const waveform=JSON.stringify({kind:'step',values,intervalMs:1000})
 const rows=Array.from({length:500},(_,i)=>csv([label,'fixture',label+'-'+String(i).padStart(4,'0'),
  'Synthetic '+i,'','float64','','',1000,'off',10000,0,1,0,false,true,waveform]))
 const form=new FormData()
 form.append('file',new Blob([[header,...rows].join('\n')],{type:'text/csv'}),'browser-rehearsal.csv')
 const preview=await api<{id:string;version:number;ready:boolean;errors:number;conflicts:number}>(rt,'/point-imports/preview','POST',form)
 expect([preview.ready,preview.errors,preview.conflicts]).toEqual([true,0,0])
 const imported=await api<{created:number}>(rt,'/point-imports/'+preview.id+'/commit','POST',{expectedVersion:preview.version})
 expect(imported.created).toBe(500)
 const points:Array<{id:string;code:string}>=[]
 for(let n=1;points.length<500;n++){
  const reply=await api<{items:typeof points;total:number}>(rt,`/points?connectionId=${id}&page=${n}&pageSize=200`)
  expect(reply.total).toBe(500)
  expect(reply.items.length).toBeGreaterThan(0)
  points.push(...reply.items)
 }
 points.sort((a,b)=>a.code.localeCompare(b.code))
 expect(new Set(points.map(x=>x.id)).size).toBe(500)
 const created=await api<{id:string;version:number}>(rt,'/screens','POST',{name:label,slug:label,mode:'hybrid'})
 const path='/screens/'+created.id
 const image=new FormData()
 image.set('file',new Blob([asset],{type:'image/png'}),'test.png')
 const meta=await api<{hash:string}>(rt,path+'/assets','POST',image)
 expect(meta.hash).toBe(scene.assets[0].hash)
 // Keep every source field except the temporary simulator point IDs.
 for(let i=0;i<points.length;i++){
  const binding=scene.objects[i*10+1].bindings[0]
  expect(binding.pointIds).toEqual([(i+1).toString(16).padStart(32,'0')])
  binding.pointIds=[points[i].id]
 }
 await api(rt,path+'/draft','PUT',{expectedVersion:created.version,scene})
 const errors:string[]=[]
 page.on('pageerror',e=>errors.push(e.name))
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 const openStart=Date.now()
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 const drawing=page.locator('.editor-center canvas').first()
 await expect(drawing).toBeVisible({timeout:30_000})
 await page.getByRole('combobox',{name:'画布缩放比例'}).selectOption('100')
 await expect.poll(()=>ink(drawing),{timeout:15_000}).toBe(true)
 const openMs=Date.now()-openStart
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 const tool=page.getByRole('toolbar',{name:'组态编辑工具条'})
 const button=(name:string)=>tool.getByRole('button',{name,exact:true})
 await button('矩形').click()
 await page.locator('.placement-overlay').click()
 const row=page.locator('button.object-row[aria-pressed="true"]')
 await expect(row).toHaveCount(1)
 const added=await row.getAttribute('data-object-id')
 expect(added).toMatch(/^[a-f0-9]{32}$/)
 await expect(row).toHaveAccessibleName(/矩形/)
 await expect(row).not.toHaveAttribute('title',added!)
 const target=page.locator('button.object-row[data-object-id="'+added+'"]')
 await button('撤销').click()
 await expect(target).toHaveCount(0)
 await button('重做').click()
 await expect(target).toHaveCount(1)
 await page.getByRole('button',{name:'保存草稿',exact:true}).click()
 type Draft={scene:typeof scene;versionId:string;screenVersion:number}
 const read=()=>api<Draft>(rt,path+'/draft')
 await expect.poll(async()=>(await read()).scene.objects.length,{timeout:20_000}).toBe(5001)
 const draft=await read()
 expect(draft.scene.objects.slice(0,5000)).toEqual(scene.objects)
 expect(draft.scene.objects[5000].id).toBe(added)
 expect(draft.scene.assets).toEqual(scene.assets)
 expect(draft.scene.layers).toEqual(scene.layers)
 const reloadStart=Date.now()
 await page.reload()
 await expect(drawing).toBeVisible({timeout:30_000})
 await page.getByRole('combobox',{name:'画布缩放比例'}).selectOption('100')
 await expect.poll(()=>ink(drawing)).toBe(true)
 const reloadMs=Date.now()-reloadStart
 await page.getByRole('tab',{name:'鹰眼',exact:true}).click()
 const overview=page.getByRole('img',{name:'画面鹰眼预览'}).locator('canvas')
 await expect(overview).toHaveCount(1)
 // At 107×80 the 60-unit ellipse is only about one pixel. Test exact
 // non-scaling pipe ink in all quadrants; at full scale require both inks.
 await expect.poll(()=>overview.evaluate((el:HTMLCanvasElement)=>{
  const {width:w,height:h}=el
  const rgba=el.getContext('2d')!.getImageData(0,0,w,h).data
  const quadrants=[0,0,0,0]
  for(let y=0;y<h;y++)for(let x=0;x<w;x++){
   const p=(y*w+x)*4
   if(rgba[p]===148&&rgba[p+1]===216&&rgba[p+2]===247&&rgba[p+3]===255)
    quadrants[Number(x>=w/2)+2*Number(y>=h/2)]++
  }
  return Math.min(...quadrants)
 })).toBeGreaterThan(50)
 const warnings:string[]=[]
 page.on('dialog',async dialog=>{
  warnings.push(dialog.message())
  if(dialog.type()==='confirm'&&dialog.message().includes('图元未绑定测点或动作（4500 条）')&&
     dialog.message().split('· ').length===2&&!dialog.message().includes('类警告未展开'))await dialog.accept()
  else await dialog.dismiss()
 })
 await page.getByRole('button',{name:'发布草稿',exact:true}).click()
 await expect(page.getByText('已发布保存的草稿',{exact:true})).toBeVisible({timeout:30_000})
 expect(warnings).toHaveLength(1)
 const shared=await api<{token:string}>(rt,path+'/tokens','POST',{expiresInHours:1})
 const viewer=await browser.newContext({viewport:{width:1440,height:900},deviceScaleFactor:1})
 try{
  await api(rt,conn+'/start','POST',{})
  const live=await viewer.newPage()
  live.on('pageerror',e=>errors.push(e.name))
  const received=live.waitForResponse(r=>new URL(r.url()).pathname==='/api/v1/runtime/'+label+'/scene')
  const startView=Date.now()
  await live.goto(rt.baseURL+'/view/'+label+'#token='+shared.token)
  const response=await received
  expect(response.status()).toBe(200)
  expect(response.headers()['x-scene-version']).toBe(draft.versionId)
  // The runtime projection deliberately omits engineering source metadata.
  // Assert both sides of that boundary; do not erase it from the draft.
  const expected=structuredClone(draft.scene.objects)
  expect(expected[9].id).toBe('imported-text')
  expect(expected[9].sourceRef.format).toBe('HT')
  expect(expected[9].compat.source.customFromHT.value).toBe(11)
  delete expected[9].sourceRef
  delete expected[9].compat
  const projected=(await response.json()).data.objects
  expect(projected[9]).not.toHaveProperty('sourceRef')
  expect(projected[9]).not.toHaveProperty('compat')
  expect(projected).toEqual(expected)
  const screen=live.getByRole('img',{name:'组态画面'}).locator('canvas').first()
  await expect(screen).toBeVisible({timeout:30_000})
  // Fit-to-page makes the 3px pipe sub-pixel. Confirm exact inks at native
  // scale, not by relaxing the color test or changing the fixture.
  const original=live.getByRole('button',{name:'原寸',exact:true})
  const toggle=live.getByRole('button',{name:'视图工具',exact:true})
  const box=await toggle.boundingBox()
  if(!box)throw Error('missing view tools')
  await live.mouse.move(box.x+5,box.y+5)
  await expect(live.locator('.view-controls')).toHaveCSS('opacity','1')
  await toggle.click({timeout:6000})
  await original.click({timeout:6000})
  await expect.poll(()=>ink(screen),{timeout:20_000}).toBe(true)
  await expect(live.locator('.app-shell,.scene-editor')).toHaveCount(0)
  expect(errors).toEqual([])
  console.log('[engineering-v1]',JSON.stringify({digest,sourceObjects:5000,publishedObjects:5001,points:500,openMs,reloadMs,openThroughPixelCheckMs:Date.now()-startView}))
 }finally{
  await viewer.close()
  await api(rt,conn+'/stop','POST',{})
 }
})
