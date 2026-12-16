import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('网格吸附在缩放画布按屏幕像素生效，多选保持间距并可跳过',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},
   body:body===undefined?undefined:JSON.stringify(body)})
  const data=await r.json();expect(r.ok,JSON.stringify(data)).toBe(true);return data.data
 }
 const s=await api('/screens','POST',{name:'吸附验收',slug:'snap-'+Date.now().toString(36),mode:'editable'})
 const root='/screens/'+s.id
 const objects=[{id:'one',x:73,y:80},{id:'two',x:150,y:110}].map((o,z)=>({id:o.id,type:'rect',layerId:'main',z,
  transform:[1,0,0,1,o.x,o.y],geometry:{width:36,height:30},style:{fill:'#245786'},bindings:[],actions:[]}))
 await api(root+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:320,height:220},
  layers:[{id:'main',visible:true}],objects,assets:[]}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+root+'/edit')
 const canvas=page.locator('.editor-center canvas').first()
 const button=(name:string)=>page.getByRole('button',{name,exact:true})
 const align=page.locator('.editor-tools summary').filter({hasText:/^对齐$/})
 await expect(canvas).toBeVisible()
 await align.click()
 await expect(button('网格吸附')).toHaveAttribute('aria-pressed','false')
 await button('网格吸附').click()
 await expect(button('网格')).toHaveAttribute('aria-pressed','true')
 const readPositions=async()=>(await api(root+'/draft')).scene.objects.map((o:any)=>o.transform.slice(4))
 const savePositions=async(positions:number[][])=>{
  if(await button('保存草稿').isEnabled())await button('保存草稿').click()
  await expect.poll(readPositions).toEqual(positions)
 }
 const drag=async(x:number,y:number,dx:number,control=false)=>{
  const b=await page.locator('.canvas-sizer').boundingBox();expect(b).not.toBeNull()
  const zoom=b!.width/320
  await page.mouse.move(b!.x+x*zoom,b!.y+y*zoom)
  await page.mouse.down()
  await page.mouse.move(b!.x+(x+dx)*zoom,b!.y+y*zoom,{steps:8})
  if(control)await page.keyboard.down('Control')
  await page.mouse.up()
  if(control)await page.keyboard.up('Control')
 }
 const original=await canvas.elementHandle()
 await drag(84,90,24)
 await savePositions([[100,80],[150,110]])
 expect(await canvas.evaluate((el,start)=>el===start,original)).toBe(true)
 await page.getByRole('combobox',{name:'画布缩放比例'}).selectOption('200')
 await page.locator('.object-row[data-object-id="one"]').click()
 await page.locator('.object-row[data-object-id="two"]').click({modifiers:['Control']})
 await drag(112,91,38)
 await savePositions([[140,80],[190,110]])
 await button('撤销').click()
 await savePositions([[100,80],[150,110]])
 await button('重做').click()
 await savePositions([[140,80],[190,110]])
 await page.locator('.object-row[data-object-id="one"]').click()
 await page.locator('.object-row[data-object-id="two"]').click({modifiers:['Control']})
 await drag(149,86,18,true)
 await savePositions([[158,80],[208,110]])
})
