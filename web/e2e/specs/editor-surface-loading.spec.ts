import {test,expect} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

const surface=/\/assets\/ScreensEditorPanel-[^/]+\.js(?:\?.*)?$/
test('management and version pages do not load the editable canvas chunk',async({page})=>{
 const rt=loadRuntime()
 const downloaded:string[]=[]
 page.on('request',r=>{if(surface.test(r.url()))downloaded.push(r.url())})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#/screens')
 await expect(page.getByRole('searchbox',{name:'搜索画面名称或标识'})).toBeVisible()
 await page.evaluate(id=>{location.hash='#/screens/'+id+'/versions'},rt.screenId)
 await expect(page.getByRole('heading',{name:'版本与发布：浏览器验收'})).toBeVisible()
 expect(downloaded).toEqual([])
 let entered=()=>{},release=()=>{}
 const ready=new Promise<void>(resolve=>{entered=resolve})
 const gate=new Promise<void>(resolve=>{release=resolve})
 await page.route(surface,async route=>{
  entered()
  await gate
  await route.continue()
 })
 try {
  await page.evaluate(id=>{location.hash='#/screens/'+id+'/edit'},rt.screenId)
  await ready
  await expect(page.getByText('正在加载画布…',{exact:true})).toBeVisible()
  await expect(page.locator('.editor-center canvas')).toHaveCount(0)
  release()
  await expect(page.locator('.editor-center canvas').first()).toBeVisible({timeout:20_000})
  expect(downloaded).toHaveLength(1)
 } finally { release() }
})

test('a failed editor chunk offers a recoverable full reload',async({page})=>{
 const rt=loadRuntime()
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.route(surface,r=>r.abort('failed'))
 await page.goto(rt.baseURL+'/#/screens/'+rt.screenId+'/edit')
 const failure=page.getByRole('alert').filter({hasText:'画布未能加载'})
 await expect(failure.getByRole('button',{name:'重新加载'})).toBeVisible()
 await page.unroute(surface)
 await failure.getByRole('button',{name:'重新加载'}).click()
 await expect(page.locator('.editor-center canvas').first()).toBeVisible({timeout:20_000})
})
