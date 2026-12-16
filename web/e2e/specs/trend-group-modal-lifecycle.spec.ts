import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

async function login(page:import('@playwright/test').Page) {
 const rt=loadRuntime()
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.setViewportSize({width:390,height:680})
 await page.goto(rt.baseURL+'/#/history',{waitUntil:'domcontentloaded'})
 return rt
}

test('新建趋势组在窄屏回焦，提交未完成不重复写，结果未知须刷新核对',async({page})=>{
 await login(page)
 const add=page.getByRole('button',{name:'添加趋势组',exact:true})
 await add.focus()
 await add.press('Enter')
 const dialog=page.getByRole('dialog',{name:'添加趋势组',exact:true})
 const field=dialog.getByLabel('趋势组名称', {exact:true})
 await expect(field).toBeFocused()
 await expect(dialog.locator('form.trend-group-dialog')).toBeInViewport({ratio:1})
 await page.keyboard.press('Shift+Tab')
 expect(await dialog.evaluate(el=>el.contains(document.activeElement))).toBe(true)
 await page.keyboard.press('Escape')
 await expect(dialog).toHaveCount(0)
 await expect(add).toBeFocused()
 let writes=0, release:()=>void=()=>{}
 const gate=new Promise<void>(resolve=>{release=resolve})
 await page.route('**/api/v1/trend-groups',async route=>{
  if(route.request().method()!=='POST'){await route.continue();return}
  writes++
  const body=route.request().postDataJSON()
  expect(body).toEqual({name:'可能已创建',description:'原描述'})
  await gate
  await route.fulfill({status:503,json:{error:{message:'模拟下游不可达'}}})
 })
 try {
  await add.press('Enter')
  await field.fill('可能已创建')
  await dialog.getByLabel('趋势组描述').fill('原描述')
  await dialog.getByRole('button',{name:'确定',exact:true}).press('Enter')
  await expect(dialog.getByRole('status')).toContainText('正在提交')
  await page.keyboard.press('Escape')
  await dialog.click({position:{x:5,y:5}})
  await page.keyboard.press('Enter')
  await expect(dialog).toBeVisible()
  await expect(dialog.getByRole('button',{name:'取消',exact:true})).toBeDisabled()
  expect(writes).toBe(1)
 } finally { release() }
 await expect(dialog.getByRole('alert')).toContainText('创建结果未知')
 await expect(field).toHaveValue('可能已创建')
 await expect(dialog.getByRole('button',{name:'确定',exact:true})).toBeDisabled()
 await page.keyboard.press('Escape')
 await expect(dialog).toHaveCount(0)
 await expect(add).toBeDisabled()
 await expect(page.getByRole('complementary',{name:'趋势组'}).getByRole('alert')).toContainText('创建结果未知')
 await expect(page.getByRole('complementary',{name:'趋势组'}).getByText('趋势组',{exact:true})).toBeFocused()
 await page.getByRole('button',{name:'刷新趋势组',exact:true}).click()
 await expect(add).toBeEnabled()
 expect(writes).toBe(1)
})

test('编辑趋势组阻止已发出的写入中关闭与双提交，409保留值和版本',async({page})=>{
 const rt=await login(page)
 const r=await fetch(rt.baseURL+'/api/v1/trend-groups',{method:'POST',headers:{
  Origin:rt.baseURL,Cookie:'session='+rt.session,'X-CSRF-Token':rt.csrf,'Content-Type':'application/json',
 },body:JSON.stringify({name:'编辑生命周期合成组',description:'已保存描述'})})
 expect(r.ok).toBe(true)
 const {data:group}=await r.json()
 const list=page.getByRole('complementary',{name:'趋势组'})
 await list.getByRole('button',{name:'刷新趋势组',exact:true}).click()
 await list.getByRole('button',{name:'编辑生命周期合成组',exact:true}).click()
 const edit=page.getByRole('button',{name:'编辑趋势组',exact:true})
 await edit.click()
 const dialog=page.getByRole('dialog',{name:'编辑趋势组'})
 const name=dialog.getByLabel('趋势组名称',{exact:true})
 await expect(name).toBeFocused()
 await page.keyboard.press('Escape')
 await expect(dialog).toHaveCount(0)
 await expect(edit).toBeFocused()
 let writes=0,release:()=>void=()=>{}
 const gate=new Promise<void>(resolve=>{release=resolve})
 await page.route('**/api/v1/trend-groups/'+group.id,async route=>{
  if(route.request().method()!=='PUT'){await route.continue();return}
  writes++
  expect(route.request().postDataJSON()).toEqual({name:'待保存输入',description:'已保存描述',pointIds:[],expectedVersion:group.version})
  await gate
  await route.fulfill({status:409,json:{error:{code:'CONFLICT',message:'趋势组已被修改'}}})
 })
 try {
  await edit.press('Enter')
  await name.fill('待保存输入')
  await dialog.getByRole('button',{name:'保存',exact:true}).press('Enter')
  await expect(dialog.getByRole('status')).toContainText('正在提交')
  await page.keyboard.press('Escape')
  await dialog.click({position:{x:5,y:5}})
  await page.keyboard.press('Enter')
  await expect(dialog.getByRole('button',{name:'取消',exact:true})).toBeDisabled()
  await expect(dialog).toBeVisible()
  expect(writes).toBe(1)
 } finally { release() }
 await expect(dialog.getByRole('alert')).toContainText('已被修改')
 await expect(name).toHaveValue('待保存输入')
 await expect(dialog.getByLabel('趋势组描述')).toHaveValue('已保存描述')
 await page.keyboard.press('Escape')
 await expect(dialog).toHaveCount(0)
 await expect(edit).toBeFocused()
 await expect(page.getByRole('heading',{name:'编辑生命周期合成组'})).toBeVisible()
 expect(writes).toBe(1)
})
