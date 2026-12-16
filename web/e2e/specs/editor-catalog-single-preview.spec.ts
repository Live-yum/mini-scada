import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('图库拖动使用一个真实 Leafer 预览，释放只插入一次',async({page})=>{
 const rt=loadRuntime()
 const base=new URL(rt.baseURL)
 await page.route('**/*',route=>{
  const u=new URL(route.request().url())
  return u.origin===base.origin?route.continue():route.abort()
 })
 await page.addInitScript(()=>{
  const original=DataTransfer.prototype.setDragImage
  const markers:Array<{isCanvas:boolean;pixel:number[];hotspot:number[]} >=[]
  Object.defineProperty(window,'__scadaCatalogNativeGhost',{value:markers})
  DataTransfer.prototype.setDragImage=function(image,x,y){
   const canvas=image instanceof HTMLCanvasElement?image:null
   markers.push({isCanvas:!!canvas, pixel:canvas?[...canvas.getContext('2d')!.getImageData(0,0,1,1).data]:[],hotspot:[x,y]})
   original.call(this,image,x,y)
  }
 })
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(base.origin+'/#/screens/'+rt.screenId+'/edit')
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 await page.getByRole('tab',{name:'图库',exact:true}).click()
 const tank=page.getByRole('button',{name:'储罐',exact:true})
 const canvas=page.getByRole('region',{name:'组态画布',exact:true})
 const counter=page.locator('.editor-status [title="画面图元总数"]')
 const initial=await counter.innerText()
 await expect(tank).toBeVisible()
 const from=(await tank.boundingBox())!
 const to=(await canvas.boundingBox())!
 await page.mouse.move(from.x+from.width/2,from.y+from.height/2)
 await page.mouse.down()
 await page.mouse.move(to.x+to.width*.53,to.y+to.height*.42,{steps:12})
 // Chromium dispatches dragover reliably on a second move at the destination.
 await page.mouse.move(to.x+to.width*.53+3,to.y+to.height*.42+4,{steps:2})
 await expect(page.getByRole('group',{name:'绘图放置区'})).toHaveCount(1)
 const observed=await page.evaluate(()=>(window as any).__scadaCatalogNativeGhost)
 expect(observed).toEqual([{isCanvas:true,pixel:[0,0,0,0],hotspot:[0,0]}])
 await expect(counter).toHaveText(initial)
 await page.mouse.up()
 await expect(page.getByRole('group',{name:'绘图放置区'})).toHaveCount(0)
 await expect(counter).not.toHaveText(initial)
 await page.getByRole('button',{name:'撤销',exact:true}).click()
 await expect(counter).toHaveText(initial)
})
