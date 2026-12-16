import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('独立平移工具拖过可编辑图元时不拖动该图元',async({page})=>{
 const rt=loadRuntime()
 async function api(tail:string,method:string,body:unknown){
  const r=await fetch(rt.baseURL+'/api/v1'+tail,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   'Content-Type':'application/json','X-CSRF-Token':rt.csrf},body:JSON.stringify(body)})
  expect(r.ok).toBe(true)
  return (await r.json()).data
 }
 const row=await api('/screens','POST',{name:'平移与拖动隔离',slug:'pan-no-node-drag',mode:'editable'})
 const path='/screens/'+row.id
 await api(path+'/draft','PUT',{expectedVersion:row.version,scene:{schemaVersion:1,mode:'editable',
  canvas:{width:1600,height:1000},layers:[{id:'l'}],assets:[],objects:[{
   id:'pan-over-me',type:'rect',layerId:'l',transform:[1,0,0,1,710,440],geometry:{width:180,height:120},style:{fill:'#1691af'},
  }]}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 await expect(page.locator('.editor-center canvas').first()).toBeVisible()
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 const pt=async()=>{
  const b=await page.locator('.canvas-sizer').boundingBox()
  if(!b)throw Error('画布未就绪')
  return {x:b.x+b.width/2,y:b.y+b.height/2,z:b.width}
 }
 let q=await pt()
 await page.mouse.move(q.x,q.y)
 await page.keyboard.down('Control')
 await page.mouse.wheel(0,-180)
 await page.keyboard.up('Control')
 await expect.poll(async()=> (await pt()).z).toBeGreaterThan(q.z)
 await page.getByRole('button',{name:'平移',exact:true}).click()
 q=await pt()
 const scroll=page.locator('.canvas-scroll')
 const before=await scroll.evaluate(el=>el.scrollLeft)
 await page.mouse.move(q.x,q.y)
 await page.mouse.down()
 await page.mouse.move(q.x-54,q.y-25,{steps:8})
 await page.mouse.up()
 await expect.poll(()=>scroll.evaluate(el=>el.scrollLeft)).toBeGreaterThan(before+10)
 await page.getByRole('button',{name:'选择',exact:true}).click()
 q=await pt()
 await page.mouse.click(q.x-5,q.y-4)
 await expect(page.locator('[data-editor-key="pan-over-me:x"]')).toHaveValue('710')
 await expect(page.locator('[data-editor-key="pan-over-me:y"]')).toHaveValue('440')
 await expect(page.getByRole('button',{name:'撤销',exact:true})).toBeDisabled()
})
