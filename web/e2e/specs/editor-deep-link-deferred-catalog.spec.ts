import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('目录扫描挂起时深链仍可打开并保存，迟到的列表不回退已打开标签版本',async({page})=>{
 test.setTimeout(75_000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const response=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const result=await response.json();expect(response.ok,JSON.stringify(result)).toBe(true);return result.data
 }
 const create=(name:string,slug:string)=>api('/screens','POST',{name,slug,mode:'editable'})
 const seed=Date.now().toString(36)
 const opened=await create('直达组态验收','direct-catalog-'+seed)
 const other=await create('后台扫描画面','deferred-catalog-'+seed)
 const path='/screens/'+opened.id
 await api(path+'/draft','PUT',{expectedVersion:opened.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:420,height:300},layers:[{id:'main'}],objects:[],assets:[]}})
 const before=await api(path)
 let release!:()=>void
 const hold=new Promise<void>(resolve=>{release=resolve})
 let requests=0
 await page.route(url=>url.pathname==='/api/v1/screens'&&url.searchParams.has('pageSize'),async route=>{
  requests++
  if(requests===1){
   await hold
   await route.fulfill({status:503,json:{error:{message:'测试：目录暂不可用'}}})
   return
  }
  // Return a real prior screen row after the screen was already saved.
  await route.fulfill({json:{data:{items:[before,other],total:2,page:1,pageSize:200,nextCursor:''}}})
 })
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 try{
  await page.goto(rt.baseURL+'/#'+path+'/edit')
  await expect(page.locator('.editor-center canvas').first()).toBeVisible()
  await expect.poll(()=>requests).toBe(1)
  const tools=page.getByRole('toolbar',{name:'组态编辑工具条'})
  const rect=tools.getByRole('button',{name:'矩形',exact:true})
  const save=page.getByRole('button',{name:'保存草稿',exact:true})
  // Explicitly turn off auto-save for statement-by-statement CAS checks.
  await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
  await rect.click()
  await page.locator('.placement-overlay').click()
  await expect(save).toBeEnabled()
  await save.click()
  await expect(page.locator('.scada-editor-bar .editor-state')).toContainText('有草稿',{timeout:30000})
  const after=await api(path)
  expect(after.version).toBe(before.version+1)
  release()
  const incomplete=page.getByRole('status').filter({hasText:'项目目录加载不全'})
  await expect(incomplete).toBeVisible()
  await incomplete.getByRole('button',{name:'重试'}).click()
  await expect(incomplete).toHaveCount(0)
  const resources=page.getByRole('complementary',{name:'资源面板'})
  await resources.getByRole('tab',{name:'图纸',exact:true}).click()
  await resources.getByRole('button',{name:'打开画面：'+other.name,exact:true}).click()
  await expect(page).toHaveURL(new RegExp(other.id+'/edit$'))
  // Switch using the already-open tab (not a fresh detail GET).
  await page.getByRole('tab',{name:opened.name,exact:true}).click()
  await expect(page).toHaveURL(new RegExp(opened.id+'/edit$'))
  await rect.click()
  await page.locator('.placement-overlay').click()
  await expect(save).toBeEnabled()
  await save.click()
  await expect.poll(async()=>(await api(path)).version).toBe(after.version+1)
  expect((await api(path+'/draft')).scene.objects).toHaveLength(2)
 }finally{release()}
})

test('新建成功后直达编辑器，后续目录等待不阻塞导入',async({page})=>{
 const rt=loadRuntime()
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#/screens')
 // The shared setup screen can be older than the first ten catalog rows.
 // Load it by its unique slug before intercepting the post-create list.
 const loaded=page.waitForResponse(response=>{
  const url=new URL(response.url())
  return url.pathname==='/api/v1/screens'&&url.searchParams.get('search')===rt.slug&&response.status()===200
 })
 await page.getByRole('searchbox',{name:'搜索画面名称或标识'}).fill(rt.slug)
 await loaded
 await expect(page.getByText('浏览器验收',{exact:true})).toBeVisible()
 let createCount=0
 let createdId=''
 let listAfterCreate=0
 let release!:()=>void
 const hold=new Promise<void>(resolve=>{release=resolve})
 await page.route(url=>url.pathname==='/api/v1/screens',async route=>{
  if(route.request().method()==='POST'){
   createCount++
   const response=await route.fetch()
   createdId=(await response.json()).data.id
   await route.fulfill({response})
   return
  }
  if(createdId&&route.request().method()==='GET'){listAfterCreate++;await hold}
  await route.continue()
 })
 try{
  await page.getByRole('button',{name:'新建图纸',exact:true}).click()
  const create=page.getByRole('dialog',{name:'新建图纸'})
  await create.getByRole('textbox',{name:'画面名称',exact:true}).fill('新建就绪验收')
  await create.getByRole('button',{name:'确定',exact:true}).click()
  await expect(page).toHaveURL(/\/screens\/[0-9a-f]{32}\/edit$/)
  expect(page.url()).toContain(createdId)
  expect(createCount).toBe(1)
  await expect(page.locator('.editor-center canvas').first()).toBeVisible()
  await expect.poll(()=>listAfterCreate).toBeGreaterThan(0)
  await expect(page.getByRole('button',{name:'导入',exact:true})).toBeEnabled()
  await expect(page.getByRole('tablist',{name:'已打开画面'}).getByRole('tab',{name:'新建就绪验收'})).toBeVisible()
 }finally{release()}
})
