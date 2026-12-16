import {test,expect,type Page} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

const scene=(objects: unknown[])=>({schemaVersion:1,canvas:{width:320,height:200},mode:'editable',layers:[{id:'main'}],assets:[],objects})
const text=(id:string,value:string)=>({id,type:'text',layerId:'main',transform:[1,0,0,1,5,5],geometry:{width:100,height:30,text:value},style:{fontSize:15},bindings:[],actions:[]})
async function fixture(page:Page,slug:string) {
 const rt=loadRuntime()
 const call=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,'X-CSRF-Token':rt.csrf,...(body?{'Content-Type':'application/json'}:{})},body:body?JSON.stringify(body):undefined})
  const j=await r.json()
  expect(r.status,JSON.stringify(j).slice(0,300)).toBe(200)
  return j.data
 }
 const screen=await call('/screens','POST',{name:slug,slug,mode:'editable'})
 const route='/screens/'+screen.id
 const old=await call(route+'/draft','PUT',{expectedVersion:1,scene:scene([text('changed','before'),text('deleted','delete')])})
 await call(route+'/publish','POST',{expectedVersion:2,confirmWarnings:true,note:'验收发布'})
 const versions=await call(route+'/versions')
 expect(versions.items[0]).toMatchObject({publisher:'admin:1',publishNote:'验收发布',published:true})
 expect(versions.items[0].publishedMs).toBeGreaterThan(0)
 const draft=await call(route+'/draft','PUT',{expectedVersion:3,scene:scene([text('changed','after'),text('inserted','new')])})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 return {call,route,old,draft,base:rt.baseURL}
}

test('compare saved versions lazily without changing draft or publication',async({page})=>{
 const f=await fixture(page,'version-compare-readonly')
 const requested:string[]=[]
 const snapshotResponses:string[]=[]
 page.on('response',r=>{if(r.url().includes('/versions/') && r.request().method()==='GET')snapshotResponses.push(r.headers()['cache-control']??'')})
 page.on('request',r=>{if(r.url().includes('/versions/') && r.method()==='GET')requested.push(r.url())})
 await page.goto(f.base+'/#'+f.route+'/versions')
 const panel=page.getByRole('region',{name:'草稿与发布差异'})
 const button=panel.getByRole('button',{name:'比较已保存版本'})
 await expect(button).toBeVisible()
 expect(requested).toHaveLength(0)
 await button.click()
 await expect(panel.getByRole('status')).toHaveText('新增 1 · 删除 1 · 修改 1')
 await expect(panel.getByRole('row',{name:/changed.*修改.*几何/})).toBeVisible()
 await expect(panel.getByRole('row',{name:/deleted.*删除/})).toBeVisible()
 expect(requested.map(u=>u.split('/').at(-1)).sort()).toEqual([f.old.versionId,f.draft.versionId].sort())
 expect(snapshotResponses).toEqual(['private, no-store','private, no-store'])
 const head=await f.call(f.route)
 expect(head).toMatchObject({version:4,draftVersionId:f.draft.versionId,publishedVersionId:f.old.versionId})
})

test('does not label a stale immutable comparison as current after another save',async({page})=>{
 const f=await fixture(page,'version-compare-race')
 let hit=()=>{},release=()=>{}
 const requestStarted=new Promise<void>(resolve=>{hit=resolve})
 const gate=new Promise<void>(resolve=>{release=resolve})
 await page.route('**/api/v1'+f.route+'/versions/'+f.draft.versionId,async route=>{
  hit()
  await gate
  await route.continue()
 })
 try {
  await page.goto(f.base+'/#'+f.route+'/versions')
  const panel=page.getByRole('region',{name:'草稿与发布差异'})
  await panel.getByRole('button',{name:'比较已保存版本'}).click()
  await requestStarted
  await f.call(f.route+'/draft','PUT',{expectedVersion:4,scene:scene([text('changed','newer')])})
  release()
  await expect(panel.getByRole('alert')).toContainText('草稿或发布版本已变化')
  await expect(panel.getByRole('status')).toHaveCount(0)
  expect((await f.call(f.route)).publishedVersionId).toBe(f.old.versionId)
 } finally { release() }
})

test('all differences remain available without mounting more than 50 rows',async({page})=>{
 const f=await fixture(page,'version-compare-page')
 await f.call(f.route+'/draft','PUT',{expectedVersion:4,scene:scene([text('changed','before'),text('deleted','delete'),...Array.from({length:54},(_,i)=>text('added'+i,'new'))])})
 await page.goto(f.base+'/#'+f.route+'/versions')
 const panel=page.getByRole('region',{name:'草稿与发布差异'})
 await panel.getByRole('button',{name:'比较已保存版本'}).click()
 await expect(panel.getByRole('status')).toHaveText('新增 54 · 删除 0 · 修改 0')
 await expect(panel.getByRole('row')).toHaveCount(51)
 await panel.getByRole('button',{name:'下一页差异'}).click()
 await expect(panel.getByRole('row')).toHaveCount(5)
 await expect(panel.getByRole('row',{name:/added53.*新增/})).toBeVisible()
})

test('the version drawer preserves dirty selection, zoom, and active drawing',async({page})=>{
 const f=await fixture(page,'version-drawer-context')
 await page.goto(f.base+'/#'+f.route+'/edit')
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 const selected=page.locator('button.object-row[data-object-id="changed"]')
 await selected.click()
 const font=page.locator('[data-editor-key="changed:fontSize"]')
 await font.fill('27')
 await font.blur()
 const zoom=page.getByLabel('画布缩放比例')
 await zoom.selectOption('150')
 const opener=page.getByRole('button',{name:'版本记录',exact:true})
 const versionsRequests:string[]=[]
 page.on('request',r=>{if(r.url().includes('/versions'))versionsRequests.push(r.url())})
 await opener.click()
 const drawer=page.getByRole('dialog',{name:'版本记录'})
 await expect(drawer).toBeVisible()
 const summary=drawer.getByRole('definition').allTextContents()
 expect(await summary).toEqual([f.draft.versionId.slice(0,8),f.old.versionId.slice(0,8)])
 await expect(drawer.getByText('画布有未保存修改')).toBeVisible()
 const restore=drawer.getByRole('button',{name:'恢复为草稿'})
 await expect(restore.first()).toBeDisabled()
 await expect(restore).toHaveCount(2)
 expect(versionsRequests.every(url=>url.includes('/api/v1'+f.route+'/versions?'))).toBe(true)
 await expect(drawer.getByRole('link',{name:'在新标签页打开版本与发布'})).toHaveAttribute('href','#'+f.route+'/versions')
 await page.keyboard.press('Escape')
 await expect(drawer).toHaveCount(0)
 await expect(opener).toBeFocused()
 await expect(selected).toHaveAttribute('aria-pressed','true')
 await expect(font).toHaveValue('27')
 await expect(zoom).toHaveValue('150')
 expect(page.url()).toBe(f.base+'/#'+f.route+'/edit')
 expect(await f.call(f.route)).toMatchObject({version:4,draftVersionId:f.draft.versionId,publishedVersionId:f.old.versionId})
})

test('compare a historical revision and restore it without replacing the live screen',async({page})=>{
 const f=await fixture(page,'version-drawer-restore')
 const {versionId:latest}=await f.call(f.route+'/draft','PUT',{expectedVersion:4,scene:scene([text('latest','latest')])})
 await page.goto(f.base+'/#'+f.route+'/edit')
 await page.getByRole('button',{name:'版本记录',exact:true}).click()
 const drawer=page.getByRole('dialog',{name:'版本记录'})
 const row=drawer.getByRole('row',{name:/^v2 .*历史版本/})
 await expect(row).toBeVisible()
 await row.getByRole('button',{name:'对照修订 2'}).click()
 const compare=drawer.getByRole('region',{name:'历史修订 2 与发布差异'})
 await compare.getByRole('button',{name:'比较历史与线上'}).click()
 await expect(compare.getByRole('status')).toHaveText('新增 1 · 删除 1 · 修改 1')
 expect(await f.call(f.route)).toMatchObject({version:5,draftVersionId:latest,publishedVersionId:f.old.versionId})
 page.once('dialog',async dialog=>{
  expect(dialog.message()).toContain('已发布画面保持不变')
  await dialog.accept()
 })
 await row.getByRole('button',{name:'恢复为草稿'}).click()
 await expect.poll(async()=> (await f.call(f.route)).version).toBe(6)
 const head=await f.call(f.route)
 expect(head.publishedVersionId).toBe(f.old.versionId)
 expect(head.draftVersionId).not.toBe(f.draft.versionId)
 expect(head.draftVersionId).not.toBe(latest)
 const draft=await f.call(f.route+'/draft')
 expect(draft.scene.objects.map((object:{id:string})=>object.id)).toEqual(['changed','inserted'])
 await expect(drawer.getByRole('definition').first()).toHaveText(head.draftVersionId.slice(0,8))
 await drawer.getByRole('button',{name:'关闭版本记录'}).click()
 await expect(page.locator('button.object-row[data-object-id="inserted"]')).toBeVisible()
})

test('version drawer explains missing online comparison before the first publish',async({page})=>{
 const f=await fixture(page,'version-drawer-unpublished')
 await f.call(f.route+'/unpublish','POST',{expectedVersion:4})
 await page.goto(f.base+'/#'+f.route+'/edit')
 await page.getByRole('button',{name:'版本记录',exact:true}).click()
 const drawer=page.getByRole('dialog',{name:'版本记录'})
 await expect(drawer.getByText('当前画面尚未发布，没有线上版本可对照。')).toBeVisible()
 await expect(drawer.getByRole('button',{name:'比较已保存版本'})).toHaveCount(0)
 await expect(drawer.getByRole('button',{name:'对照修订 1'})).toBeDisabled()
})
