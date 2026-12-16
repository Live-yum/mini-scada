import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('旋转缩放父组下实际位置命中，微移与拖动只改子图元本地矩阵',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const data=await r.json();expect(r.ok,JSON.stringify(data).slice(0,200)).toBe(true);return data.data
 }
 const screen=await api('/screens','POST',{name:'父组坐标验证',slug:'nested-matrix-'+Date.now().toString(36),mode:'editable'})
 const path='/screens/'+screen.id
 const group=(id:string,transform:number[],parentId?:string)=>({id,type:'group',layerId:'main',transform,parentId,geometry:{width:0,height:0},style:{},bindings:[],actions:[]})
 const objects=[group('rotated',[0,1,-1,0,300,60]),group('scaled',[2,0,0,3,16,5],'rotated'),
  {id:'local-leaf',type:'rect',layerId:'main',parentId:'scaled',transform:[1,0,0,1,7,11],geometry:{width:20,height:10},
   style:{fill:'#294b66'},bindings:[],actions:[]}]
 await api(path+'/draft','PUT',{expectedVersion:screen.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:500,height:400},
  layers:[{id:'main'}],assets:[],objects}})
 const read=async()=>(await api(path+'/draft')).scene.objects
 const before=await read()
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 const surface=page.locator('.editor-center canvas').first()
 await expect(surface).toBeVisible({timeout:25_000})
 const original=await surface.elementHandle()
 const worldPoint=async(x:number,y:number)=>{
  const box=await page.locator('.canvas-sizer').boundingBox()
  if(!box)throw Error('没有可用画布')
  return {x:box.x+x*box.width/500,y:box.y+y*box.height/400}
 }
 const clickWorld=async(x:number,y:number)=>{
  const point=await worldPoint(x,y)
  await page.mouse.click(point.x,point.y)
 }
 // Verify the same precise world location is painted and then hit-tested.
 await expect.poll(()=>surface.evaluate((canvas:HTMLCanvasElement)=>{
  const b=canvas.getBoundingClientRect(),page=canvas.closest('.canvas-sizer')!.getBoundingClientRect()
  const x=Math.floor((page.x-b.x+page.width*235/500)*canvas.width/b.width)
  const y=Math.floor((page.y-b.y+page.height*110/400)*canvas.height/b.height)
  return [...canvas.getContext('2d')!.getImageData(x,y,1,1).data]
 })).toEqual([41,75,102,255])
 await clickWorld(235,110)
 const picked=page.locator('button.object-row[data-object-id="local-leaf"]')
 await expect(picked).toHaveAttribute('aria-pressed','true')
 await page.getByRole('region',{name:'组态画布'}).focus()
 await page.keyboard.press('Shift+ArrowRight')
 const save=page.getByRole('button',{name:'保存草稿',exact:true})
 await save.click()
 await expect.poll(async()=>(await read())[2].transform[5]).toBeCloseTo(11-10/3,8)
 const moved=await read()
 expect(moved.slice(0,2)).toEqual(before.slice(0,2))
 expect(moved[2].transform.slice(0,5)).toEqual([1,0,0,1,7])
 await page.locator('.editor-tools summary').filter({hasText:/^编辑$/}).click()
 await page.getByRole('button',{name:'清空选择',exact:true}).click()
 await expect(picked).toHaveAttribute('aria-pressed','false')
 await clickWorld(268,110)
 await expect(picked).toHaveAttribute('aria-pressed','true')
 const start=await worldPoint(251,107),end=await worldPoint(266,115)
 await page.mouse.move(start.x,start.y)
 await page.mouse.down()
 await page.mouse.move(end.x,end.y,{steps:16})
 await page.keyboard.down('Control')
 await page.mouse.up()
 await page.keyboard.up('Control')
 await save.click()
 await expect.poll(async()=>(await read())[2].transform[5]).toBeCloseTo(11-10/3-5,1)
 const dragged=await read()
 expect(dragged[2].transform[4]).toBeCloseTo(11,1)
 expect(dragged.slice(0,2)).toEqual(before.slice(0,2))
 expect(await surface.evaluate((canvas,start)=>canvas===start,original)).toBe(true)
 const undo=page.getByRole('button',{name:'撤销',exact:true})
 await undo.click()
 await save.click()
 await expect.poll(async()=>(await read())[2].transform[5]).toBeCloseTo(11-10/3,8)
 await undo.click()
 await save.click()
 await expect.poll(async()=>(await read())[2].transform[5]).toBe(11)
})
