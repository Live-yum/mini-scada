import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('设备编组和组内移动保留管道锚点，连接管道本体仍留根层',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const result=await r.json();expect(r.ok,JSON.stringify(result).slice(0,300)).toBe(true);return result.data
 }
 const slug='group-pipe-guard-'+Date.now().toString(36)
 const screen=await api('/screens','POST',{name:'组合与管道锚点',slug,mode:'editable'})
 const path='/screens/'+screen.id
 const anchor={objectId:'device-a',side:'right'}
 const device=(id:string,x:number)=>({id,type:'rect',layerId:'main',transform:[1,0,0,1,x,100],
  geometry:{width:50,height:30},style:{fill:'#294b66'},bindings:[],actions:[]})
 const pipe={id:'pipe',type:'polyline',layerId:'main',transform:[1,0,0,1,130,115],
  geometry:{width:125,height:1,points:[{x:0,y:0},{x:125,y:0}],closed:false},style:{stroke:'#245976',strokeWidth:2},bindings:[],actions:[],
  pipeTopology:{version:1,start:anchor,waypoints:[{point:{x:130,y:115},verticalFirst:false},{point:{x:255,y:115},verticalFirst:false}]}}
 await api(path+'/draft','PUT',{expectedVersion:screen.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:500,height:320},
  layers:[{id:'main'}],assets:[],objects:[device('device-a',80),device('device-b',300),pipe]}})
 const before=await api(path+'/draft')
 expect(before.scene.objects.find((o:any)=>o.id==='pipe').pipeTopology.start).toEqual(anchor)
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 await expect(page.locator('.editor-center canvas').first()).toBeVisible({timeout:25_000})
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 await page.getByRole('tab',{name:'列表',exact:true}).click()
 await page.locator('button.object-row[data-object-id="device-a"]').click()
 await page.locator('button.object-row[data-object-id="device-b"]').click({modifiers:['Control']})
 const button=(name:string)=>page.getByRole('button',{name,exact:true})
 const group=async()=>{
  await page.locator('.editor-tools summary').filter({hasText:/^编辑$/}).click()
  await button('组合').click()
 }
 const read=async()=>(await api(path+'/draft')).scene.objects
 await group()
 await button('保存草稿').click()
 await expect.poll(async()=>(await read()).length).toBe(4)
 const grouped=await read()
 expect(grouped.find((o:any)=>o.id==='device-a').parentId).toBe(grouped.at(-1).id)
 expect(grouped.find((o:any)=>o.id==='pipe').pipeTopology.start).toEqual(anchor)
 expect(grouped.find((o:any)=>o.id==='pipe').pipeTopology.waypoints[0].point).toEqual({x:130,y:115})
 await page.locator('button.object-row[data-object-id="device-a"]').click()
 const x=page.locator('input[data-editor-key="device-a:x"]')
 await expect(x).toHaveValue('80')
 await x.fill('100')
 await x.press('Tab')
 await button('保存草稿').click()
 await expect.poll(async()=>(await read()).find((o:any)=>o.id==='pipe').pipeTopology.waypoints[0].point.x).toBe(150)
 const moved=await read()
 expect(moved.find((o:any)=>o.id==='pipe').pipeTopology.start).toEqual(anchor)
 expect(moved.find((o:any)=>o.id==='pipe').parentId??null).toBeNull()
 await page.locator('button.object-row[data-object-id="pipe"]').click()
 await page.locator(`button.object-row[data-object-id="${grouped.at(-1).id}"]`).click({modifiers:['Control']})
 await group()
 await expect(page.getByText('组合未执行：连接管道须保留在根层，可单独组合连接设备',{exact:true})).toBeVisible()
 expect(await read()).toEqual(moved)
 await page.reload()
 await expect(page.locator('.editor-center canvas').first()).toBeVisible()
 await page.getByRole('tab',{name:'列表',exact:true}).click()
 await page.locator('button.object-row[data-object-id="device-a"]').click()
 await expect(x).toHaveValue('100')
 expect(await read()).toEqual(moved)
 const version=(await api(path)).version
 await api(path+'/publish','POST',{expectedVersion:version,confirmWarnings:true})
 const published=(await api('/runtime/'+slug+'/scene')).objects
 const finalPipe=published.find((o:any)=>o.id==='pipe')
 // Runtime strips editor-only anchor metadata while keeping materialized pixels.
 expect(finalPipe.pipeTopology).toBeUndefined()
 const first=finalPipe.geometry.points[0]
 expect([first.x+finalPipe.transform[4],first.y+finalPipe.transform[5]]).toEqual([150,115])
 expect(published.find((o:any)=>o.id==='device-a').parentId).toBe(grouped.at(-1).id)
 await page.goto(rt.baseURL+'/view/'+slug)
 await expect(page.locator('canvas').first()).toBeVisible()
})
