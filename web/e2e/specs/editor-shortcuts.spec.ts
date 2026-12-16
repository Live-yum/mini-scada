import {expect,test,type Page} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

async function openEditor(page:Page){
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const payload=await r.json()
  expect(r.ok,JSON.stringify(payload)).toBe(true)
  return payload.data
 }
 const suffix=Date.now().toString(36)
 const screen=await api('/screens','POST',{name:'编辑器快捷键验收 '+suffix,slug:'shortcuts-'+suffix,mode:'editable'})
 const path='/screens/'+screen.id
 const rect=(id:string,x:number)=>({id,type:'rect',layerId:'main',z:x,transform:[1,0,0,1,x,150],
  geometry:{width:40,height:40},style:{fill:'#17859d'},bindings:[],actions:[]})
 await api(path+'/draft','PUT',{expectedVersion:screen.version,scene:{schemaVersion:1,mode:'editable',
  canvas:{width:1024,height:768},layers:[{id:'main',visible:true}],assets:[],objects:[rect('pump-a',100),rect('pump-b',200)]}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 const canvas=page.getByRole('region',{name:'组态画布',exact:true})
 await expect(canvas.locator('canvas').first()).toBeVisible()
 return {canvas, read:async()=>(await api(path+'/draft')).scene.objects}
}

test('画布快捷键组合、解组、复制、原位复制、撤销和保存，文字输入不会误删图元',async({page})=>{
 const {canvas,read}=await openEditor(page)
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 const writes:string[]=[]
 page.on('request',request=>{
  if(request.method()==='PUT'&&/\/api\/v1\/screens\/[a-f0-9]{32}\/draft$/.test(new URL(request.url()).pathname))writes.push(request.method())
 })
 const status=page.locator('.editor-status')
 const row=(id:string)=>page.locator('.object-row[data-object-id="'+id+'"]')
 await canvas.press('Control+a')
 await expect(status).toContainText('选中 2')
 await canvas.press('Control+g')
 await expect(page.locator('.object-row[data-object-id^="group-"]')).toHaveCount(1)
 await canvas.press('Control+Shift+g')
 await expect(page.locator('.object-row[data-object-id^="group-"]')).toHaveCount(0)
 await row('pump-a').click()
 await canvas.press('Control+c')
 await canvas.press('Control+v')
 await expect(status).toContainText('图元 3')
 await canvas.press('Control+z')
 await expect(status).toContainText('图元 2')
 await canvas.press('Control+Shift+z')
 await expect(status).toContainText('图元 3')
 await canvas.press('Control+z')
 await row('pump-a').click()
 await canvas.press('Control+d')
 await expect(status).toContainText('图元 3')
 await canvas.press('Control+s')
 await expect.poll(async()=>(await read()).length).toBe(3)
 expect(writes).toEqual(['PUT'])
 const objects=await read()
 expect(objects.filter((o:any)=>o.transform[4]===100)).toHaveLength(2)
 await row('pump-a').click()
 const search=page.getByRole('searchbox',{name:'查找图元'})
 await search.fill('pump-a')
 await search.press('Control+a')
 await search.press('Backspace')
 await expect(search).toHaveValue('')
 await search.press('d')
 await expect(search).toHaveValue('d')
 await expect(status).toContainText('图元 3')
 expect((await read()).length).toBe(3)
})

test('快捷帮助列出实际操作；空格拖动平移后返回选择，不移动图元',async({page})=>{
 const {canvas,read}=await openEditor(page)
 await page.getByLabel('编辑器操作说明',{exact:true}).click()
 await expect(page.getByText('空格 + 拖动 / + 或 - / F',{exact:true})).toBeVisible()
 await page.getByLabel('编辑器操作说明',{exact:true}).click()
 const zoom=page.getByRole('combobox',{name:'画布缩放比例',exact:true})
 await zoom.selectOption('200')
 const before=Number(await zoom.inputValue())
 await canvas.press('-')
 await expect.poll(async()=>Number(await zoom.inputValue())).toBeLessThan(before)
 await canvas.press('Shift+Equal')
 await expect.poll(async()=>Number(await zoom.inputValue())).toBeGreaterThan(140)
 await canvas.press('f')
 await expect.poll(async()=>Number(await zoom.inputValue())).toBeLessThan(100)
 await zoom.selectOption('200')
 await canvas.evaluate(el=>{el.scrollLeft=0;el.scrollTop=0})
 const beforeDrag=await read()
 const box=(await canvas.boundingBox())!
 await canvas.focus()
 await page.keyboard.down('Space')
 await expect(canvas).toHaveClass(/pan-cursor/)
 await page.mouse.move(box.x+Math.min(290,box.width-50),box.y+Math.min(360,box.height-60))
 await page.mouse.down()
 await page.mouse.move(box.x+110,box.y+140,{steps:8})
 await page.mouse.up()
 expect(await canvas.evaluate(el=>el.scrollLeft+el.scrollTop)).toBeGreaterThan(30)
 await page.keyboard.up('Space')
 await expect(canvas).not.toHaveClass(/pan-cursor/)
 expect(await read()).toEqual(beforeDrag)
})
