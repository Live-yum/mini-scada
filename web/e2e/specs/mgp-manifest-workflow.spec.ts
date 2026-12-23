// Run this spec under Mini SCADA web/e2e/specs with MGP_VERIFY_INVENTORY
// pointing at a manifest: [{name,path,sha256,kind,bytes,sources:[]}].
import {createHash} from 'node:crypto'
import {appendFileSync,readFileSync} from 'node:fs'
import {basename,dirname,resolve} from 'node:path'
import {expect,test,type Page} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

type Sample={name:string;path:string;sha256:string;kind?:string;bytes:number;sources:string[]}
const input=process.env.MGP_VERIFY_INVENTORY
// Ordinary CI does not have confidential plant drawings. The explicit gate
// below fails on missing/corrupt input instead of reporting a green empty run.
if(!input&&process.env.MGP_VERIFY_REQUIRED==='1'){
 throw Error('MGP_VERIFY_REQUIRED=1 requires MGP_VERIFY_INVENTORY.')
}
if(!input) test.skip('external MGP manifest is not specified',()=>{})
const all:Sample[]=input?JSON.parse(readFileSync(input,'utf8')):[]
if(input&&(!Array.isArray(all)||!all.length))throw Error('The MGP inventory is empty or invalid.')
const hashes=new Set<string>()
for(const sample of all){
 if(!sample||typeof sample.path!=='string'||!sample.path||typeof sample.name!=='string'
  || !/^[0-9a-f]{64}$/.test(sample.sha256)|| !Number.isSafeInteger(sample.bytes)||sample.bytes<=0
  ||!Array.isArray(sample.sources)||!sample.sources.length
  ||sample.sources.some(value=>typeof value!=='string'||!value))throw Error('Invalid manifest entry.')
 sample.path=resolve(dirname(input!),sample.path)
 if(sample.name!==basename(sample.path)||!sample.name.toLowerCase().endsWith('.mgp'))throw Error('Invalid MGP path or filename.')
 if(hashes.has(sample.sha256))throw Error('Duplicate MGP content in manifest: '+sample.sha256)
 hashes.add(sample.sha256)
}
const evidence=process.env.MGP_VERIFY_EVIDENCE
const mode=process.env.MGP_VERIFY_MODE || 'editable'
if(!['editable','appearance','hybrid'].includes(mode))throw Error('Invalid MGP_VERIFY_MODE')

for(const [index,sample] of all.entries()) {
 test(`MGP · ${sample.name} · ${sample.sha256.slice(0,8)}`, async({page})=>{
  test.setTimeout(120_000)
  page.setDefaultTimeout(8_000)
  const runtime=loadRuntime(),base=runtime.baseURL
  const slug='verify-mgp-'+(index+1)+'-'+sample.sha256.slice(0,8)
  const filename=sample.name, marker='MGP 验收 '+String(index+1).padStart(2,'0')+' '+sample.sha256.slice(0,8)
  const result:any={name:filename,sha256:sample.sha256,kind:sample.kind??'MGP',slug,stages:{}}
  const capture=async(path:string,method='GET',body?:unknown)=>{
   const response=await fetch(base+'/api/v1'+path,{method,headers:{Cookie:'session='+runtime.session,Origin:base,
    ...(body===undefined?{}:{'X-CSRF-Token':runtime.csrf,'Content-Type':'application/json'})},
    body:body===undefined?undefined:JSON.stringify(body)})
   const payload=await response.json()
   expect(response.ok,`${method} ${path}: ${JSON.stringify(payload).slice(0,600)}`).toBe(true)
   return {data:payload.data,headers:response.headers}
  }
  const api=async (...a:Parameters<typeof capture>)=>(await capture(...a)).data
  const errors:string[]=[]
  page.on('pageerror',error=>errors.push(error.message))
  page.on('dialog',dialog=>dialog.accept())
  await page.context().addCookies([{name:'session',value:runtime.session,domain:'127.0.0.1',path:'/'}])
  let step='verify-input'
  const setStage=(s:string)=>{result.stages[step]={state:'pass',durationMs:Date.now()-started};step=s;started=Date.now()}
  let started=Date.now()
  try{
   const bytes=readFileSync(sample.path)
   expect(bytes.length,'manifest byte count').toBe(sample.bytes)
   expect(createHash('sha256').update(bytes).digest('hex'),'manifest SHA-256').toBe(sample.sha256)
   setStage('create')
   const screen=await api('/screens','POST',{name:'全量验收 '+(index+1),slug,mode:'editable'})
   let route='/screens/'+screen.id
   await page.goto(base+'/#'+route+'/edit')
   await expect(page.locator('.scene-editor')).toBeVisible()
   setStage('import')
   const importButton=page.getByRole('button',{name:'导入',exact:true})
   await expect(importButton).toBeEnabled({timeout:25_000})
   const [chooser]=await Promise.all([page.waitForEvent('filechooser',{timeout:25_000}),importButton.click({timeout:25_000})])
   await chooser.setFiles(sample.path)
   const dialog=page.getByRole('dialog',{name:'导入图纸'})
   const select=dialog.getByLabel('导入模式')
   await expect(select).toHaveValue('editable')
   await select.selectOption(mode)
   await dialog.getByRole('button',{name:'新建图纸',exact:true}).click()
   // Wait for a definite terminal state, so parser failures retain their actual error text.
   const success=page.locator('.editor-status .status-message').filter({hasText:'已导入「'+filename+'」'})
   const failure=page.locator('.alert.error')
   await expect(success.or(failure).first()).toBeVisible({timeout:50_000})
   if(await failure.count())throw Error((await failure.allTextContents()).join('; '))
   expect((await api(route)).draftVersionId).toBeFalsy()
   route=new URL(page.url()).hash.slice(1,-5)
   expect(route).not.toBe('/screens/'+screen.id)
   const imported=await api(route+'/draft')
   result.importNotice=(await success.innerText()).trim()
   result.importCount=imported.scene.objects.length
   result.importMode=imported.scene.mode
   expect(result.importMode).toBe(mode)
   result.originalPublished=Boolean((await api(route)).publishedVersionId)
   expect(result.originalPublished).toBe(false)
   setStage('edit')
   await markDrawing(page,imported.scene,marker,result)
   setStage('save')
   await page.getByRole('button',{name:'保存草稿',exact:true}).click()
   await expect.poll(async()=> (await api(route)).draftVersionId,{timeout:20_000}).not.toBe(imported.versionId)
   const persisted=await api(route+'/draft')
   expect(persisted.versionId).not.toBe(imported.versionId)
   const object=persisted.scene.objects.find((o:any)=>o.id===result.editedID||o.geometry?.text===marker)
   expect(object?.geometry?.text).toBe(marker)
   if(result.editedID) {
    const before=imported.scene.objects.find((o:any)=>o.id===result.editedID)
    expect(object.transform).toEqual(before.transform)
    expect(object.style).toEqual(before.style)
    expect(object.bindings).toEqual(before.bindings)
    expect(object.actions).toEqual(before.actions)
   }
   result.savedCount=persisted.scene.objects.length
   expect(result.savedCount).toBe(result.importCount+(result.editedID?0:1))
   setStage('publish')
   await page.getByRole('button',{name:'发布草稿',exact:true}).click()
   await expect.poll(async()=> (await api(route)).publishedVersionId,{timeout:25_000}).toBe(persisted.versionId)
   const head=await api(route)
   expect(head.publishedVersionId).toBe(persisted.versionId)
   result.slug=head.slug
   const published=await capture('/runtime/'+head.slug+'/scene')
   expect(published.headers.get('X-Scene-Version')).toBe(persisted.versionId)
   expect(published.data.objects.find((o:any)=>o.id===object.id)?.geometry?.text).toBe(marker)
   result.versionVerified=true
   setStage('runtime')
   await page.goto(base+'/view/'+head.slug)
   await expect(page.getByRole('img',{name:/^(组态画面|只读运行画面)$/}).locator('canvas').first()).toBeVisible({timeout:20_000})
   setStage('reload')
   await page.reload()
   await expect(page.getByRole('img',{name:/^(组态画面|只读运行画面)$/}).locator('canvas').first()).toBeVisible({timeout:20_000})
   setStage('restore')
   const restored=await api(route+'/versions/'+imported.versionId+'/restore','POST',{expectedVersion:head.version})
   expect(restored.screenVersion).toBe(head.version+1)
   const draft=await api(route+'/draft')
   expect(draft.versionId).toBe(restored.versionId)
   expect(draft.versionId).not.toBe(imported.versionId)
   expect(draft.scene).toEqual(imported.scene)
   const live=await capture('/runtime/'+head.slug+'/scene')
   expect(live.headers.get('X-Scene-Version')).toBe(persisted.versionId)
   expect(live.data.objects.find((o:any)=>o.id===object.id)?.geometry?.text).toBe(marker)
   result.restoreVerified=true
   expect(errors).toEqual([])
   setStage('done')
  }catch(error){
   result.stages[step]={state:'fail',durationMs:Date.now()-started,error:String(error).replace(/\u001b\[[0-9;]*m/g,'').slice(0,2000)}
   throw error
  }finally{
   if(evidence)appendFileSync(evidence,JSON.stringify(result)+'\n')
  }
 })
}

async function markDrawing(page:Page,scene:any,marker:string,result:any){
 const style=page.getByRole('tablist',{name:'检查器分类'}).getByRole('tab',{name:'样式',exact:true})
 const list=page.getByRole('tab',{name:'列表',exact:true})
 await list.click()
 const search=page.getByRole('searchbox',{name:'查找图元'})
 const candidates=scene.objects.filter((o:any)=>o.type==='text'&&typeof o.id==='string'&&/^[\w-]+$/.test(o.id)&&!o.locked&&o.visible!==false).slice(0,20)
 const rows=page.locator('.object-row[data-object-id]')
 for(const candidate of candidates){
  // Virtualized lists only mount visible rows. Search their stable IDs to
  // exercise imported text even when it is far below the first viewport.
  await search.fill(candidate.id)
  const row=rows.and(page.locator('[data-object-id="'+candidate.id+'"]')).first()
  if(!await row.count())continue
  await row.click()
  await style.click()
  const field=page.locator(`[data-editor-key="${candidate.id}:text"]`)
  if(!await field.isVisible()||!await field.isEnabled())continue
  await field.fill(marker);await field.blur()
  await expect(field).toHaveValue(marker)
  result.editMethod='修改原有文本'
  result.editedID=candidate.id
  return
 }
 await search.clear()
 const toolbar=page.getByRole('toolbar',{name:'组态编辑工具条'})
 await toolbar.getByRole('button',{name:'文本',exact:true}).click()
 await page.locator('.placement-overlay').click()
 await style.click()
 const field=page.getByRole('textbox',{name:'内容',exact:true})
 await field.fill(marker);await field.blur()
 await expect(field).toHaveValue(marker)
 result.editMethod='新增验收文本并改写'
}
