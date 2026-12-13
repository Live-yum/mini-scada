import {test,expect,type Page} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

async function setup(page:Page, sameDestination=false) {
 const rt=loadRuntime()
 const call=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
    'X-CSRF-Token':rt.csrf,...(body?{'Content-Type':'application/json'}:{})},body:body?JSON.stringify(body):undefined})
  const j=await r.json()
  expect(r.ok,JSON.stringify(j).slice(0,350)).toBe(true)
  return j.data
 }
 const suffix=sameDestination?'shared':'separate'
 const drawing=(objects:unknown[]=[])=>({schemaVersion:1,mode:'editable',canvas:{width:1600,height:900,background:'#ffffff',fit:'none',align:'top-left',overflow:'auto'},layers:[{id:'main'}],assets:[],objects})
 async function publish(slug:string,objects:unknown[]=[]) {
  const screen=await call('/screens','POST',{name:slug,slug,mode:'editable'})
  await call('/screens/'+screen.id+'/draft','PUT',{expectedVersion:1,scene:drawing(objects)})
  await call('/screens/'+screen.id+'/publish','POST',{expectedVersion:2,confirmWarnings:true})
  return await call('/screens/'+screen.id)
 }
 const single=await publish('gesture-click-'+suffix)
 const double= sameDestination?single:await publish('gesture-double-'+suffix)
 const source=await publish('gesture-source-'+suffix,[
  {id:'backplate',type:'rect',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:1600,height:900},style:{fill:'#fff'},bindings:[],actions:[]},
  {id:'navigation-rectangle',type:'rect',layerId:'main',
  transform:[1,0,0,1,160,120],geometry:{width:200,height:90},style:{fill:'#1565c0'},bindings:[],
  actions:[{type:'navigate',trigger:'click',targetScreenId:single.id},{type:'navigate',trigger:'dblclick',targetScreenId:double.id}]}])
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 const requests:string[]=[]
 page.on('request',r=>{
  const url=new URL(r.url())
  if(url.pathname===`/api/v1/runtime/${source.slug}/navigation`)requests.push(url.searchParams.get('trigger')??'legacy')
 })
 async function open() {
  await page.goto(rt.baseURL+'/view/'+source.slug)
  const host=page.locator('.viewer .canvas').first()
  const canvas=host.locator('canvas').first()
  await expect(canvas).toBeVisible()
  await expect.poll(()=>canvas.evaluate((c:HTMLCanvasElement)=>{
   const box=c.getBoundingClientRect()
   const px=c.getContext('2d')?.getImageData(Math.round(220*c.width/box.width),Math.round(155*c.height/box.height),1,1).data
   return px?.[0]===21&&px?.[1]===101&&px?.[2]===192
  })).toBe(true)
  const box=await host.boundingBox()
  if(!box)throw Error('Runtime canvas has no position')
  return {x:box.x+220,y:box.y+155}
 }
 return {open,requests,single,double,source}
}

test('one published object selects independent targets for click and double-click without a ghost click',async({page})=>{
 const f=await setup(page)
 const a=await f.open()
 // A drag beginning on the interactive shape has no navigation side effect.
 await page.mouse.move(a.x,a.y);await page.mouse.down();await page.mouse.move(a.x-90,a.y+16,{steps:5});await page.mouse.up()
 await expect.poll(()=>page.locator('.viewer .scene-wrap').evaluate(el=>el.scrollLeft)).toBeGreaterThan(0)
 await page.waitForTimeout(450)
 expect(f.requests).toEqual([])
 await expect(page).toHaveURL(new RegExp('/view/'+f.source.slug+'$'))
 const shifted=await page.locator('.viewer .canvas').first().boundingBox()
 if(!shifted)throw Error('Runtime canvas has no position after pan')
 const b={x:shifted.x+220,y:shifted.y+155}
 await page.mouse.dblclick(b.x,b.y,{delay:30})
 await expect(page).toHaveURL(new RegExp('/view/'+f.double.slug+'\\?version='+f.double.publishedVersionId+'$'))
 expect(f.requests).toEqual(['dblclick'])
 const c=await f.open()
 await page.mouse.click(c.x,c.y)
 await expect(page).toHaveURL(new RegExp('/view/'+f.single.slug+'\\?version='+f.single.publishedVersionId+'$'))
 expect(f.requests).toEqual(['dblclick','click'])
})

test('two actions can save and publish the same destination and still dispatch once',async({page})=>{
 const f=await setup(page,true)
 const a=await f.open()
 await page.mouse.dblclick(a.x,a.y)
 await expect(page).toHaveURL(new RegExp('/view/'+f.double.slug+'\\?version='+f.double.publishedVersionId+'$'))
 expect(f.requests).toEqual(['dblclick'])
})

test('发布页保留测点提示和双击趋势，不展示操作面板',async({page})=>{
 const rt=loadRuntime()
 const call=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
    'X-CSRF-Token':rt.csrf,...(body?{'Content-Type':'application/json'}:{})},body:body?JSON.stringify(body):undefined})
  const j=await r.json()
  expect(r.ok,JSON.stringify(j).slice(0,350)).toBe(true)
  return j.data
 }
 const drawing=(objects:unknown[]=[])=>({schemaVersion:1,mode:'editable',canvas:{width:1600,height:900,background:'#ffffff',fit:'none',align:'top-left',overflow:'auto'},layers:[{id:'main'}],assets:[],objects})
 async function publish(slug:string,objects:unknown[]=[]) {
  const screen=await call('/screens','POST',{name:slug,slug,mode:'editable'})
  await call('/screens/'+screen.id+'/draft','PUT',{expectedVersion:1,scene:drawing(objects)})
  await call('/screens/'+screen.id+'/publish','POST',{expectedVersion:2,confirmWarnings:true})
  return await call('/screens/'+screen.id)
 }

 const code='MIX'+Date.now()
 const channel=await call('/connections','POST',{name:code,protocol:'simulator',options:{}})
 const point=await call('/points','POST',{connectionId:channel.id,code,name:'交互压力',type:'float64',unit:'kPa',
  scanMs:500,historyMode:'off',source:{kind:'constant',value:8}})
 const source=await publish('gesture-popup-trend',[{id:'indicator',type:'rect',layerId:'main',
  transform:[1,0,0,1,160,120],geometry:{width:200,height:90},style:{fill:'#1565c0'},bindings:[],
  actions:[{type:'popup',trigger:'click',pointId:point.id},{type:'history',trigger:'dblclick',pointId:point.id}]}])
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/view/'+source.slug)
 const host=page.locator('.viewer .canvas').first()
 await expect(host.locator('canvas').first()).toBeVisible()
 const popup=page.getByRole('heading',{name:'图元测点',exact:true})
 const history=page.getByRole('heading',{name:/图元测点历史/})
 await host.click({position:{x:60,y:35}})
 await expect(popup).toBeVisible()
 await page.getByRole('button',{name:'关闭',exact:true}).click()
 await host.dblclick({position:{x:60,y:35}})
 await expect(history).toBeVisible()
 await expect(popup).toHaveCount(0)
 await page.getByRole('button',{name:'关闭',exact:true}).click()
 await expect(history).toHaveCount(0)
 await expect(page.locator('.runtime-shortcuts')).toHaveCount(0)
 await expect(page.getByText('图元操作',{exact:true})).toHaveCount(0)
})
