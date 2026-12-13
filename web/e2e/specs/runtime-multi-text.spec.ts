import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('published sum, minimum and maximum require both good simulated points',async({page})=>{
 test.setTimeout(90_000)
 const rt=loadRuntime(), slug='runtime-multi-aggregate'
 const call=async(path:string,method='GET',body?:unknown)=>{
  const response=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{
   Cookie:'session='+rt.session,Origin:rt.baseURL,'X-CSRF-Token':rt.csrf,...(body?{'Content-Type':'application/json'}:{})
  },body:body?JSON.stringify(body):undefined})
  const json=await response.json()
  expect(response.status,JSON.stringify(json).slice(0,400)).toBe(200)
  return json.data
 }
 const connections:string[]=[], points:string[]=[]
 for(const [i,value] of [3.25,7.5].entries()){
  const c=await call('/connections','POST',{name:'Aggregate simulator '+i,protocol:'simulator',options:{}})
  const p=await call('/points','POST',{connectionId:c.id,code:'multi-text-'+i,name:'Numeric input '+i,type:'float64',
   scanMs:100,source:{kind:'constant',value},historyMode:'off'})
  connections.push(c.id);points.push(p.id)
 }
 const screen=await call('/screens','POST',{name:'Published aggregates',slug,mode:'editable'})
 const route='/screens/'+screen.id
 const scene={schemaVersion:1,mode:'editable',canvas:{width:400,height:240},layers:[{id:'main'}],assets:[],
  objects:['sum','min','max'].map((op,i)=>({id:op,type:'text',layerId:'main',transform:[1,0,0,1,40,35+55*i],
   geometry:{width:250,height:35,text:'…'},style:{fill:'#112233',fontSize:23},actions:[],
   bindings:[{property:'text',op,pointIds:points,params:{decimals:2,suffix:' '+op.toUpperCase()},badPolicy:'placeholder'}]}))}
 const draft=await call(route+'/draft','PUT',{expectedVersion:screen.version,scene})
 await call(route+'/publish','POST',{expectedVersion:screen.version+1,confirmWarnings:true})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.addInitScript(()=>{
  const prior=CanvasRenderingContext2D.prototype.fillText
  const paints:string[]=[]
  ;(window as any).__multiTexts=paints
  CanvasRenderingContext2D.prototype.fillText=function(...args){
   if(typeof args[0]==='string' && !paints.includes(args[0]))paints.push(args[0])
   return Reflect.apply(prior,this,args)
  }
 })
 await page.goto(rt.baseURL+'/view/'+slug)
 await expect(page.getByRole('img',{name:/^(组态画面|只读运行画面)$/}).locator('canvas').first()).toBeVisible({timeout:25_000})
 for(const connection of connections)await call('/connections/'+connection+'/start','POST',{})
 const expected=['10.75 SUM','3.25 MIN','7.50 MAX']
 await expect.poll(()=>page.evaluate(expected=>expected.every(text=>(window as any).__multiTexts.includes(text)),expected),{timeout:25_000}).toBe(true)
 await page.evaluate(()=>{(window as any).__multiTexts.length=0})
 await call('/connections/'+connections[1]+'/stop','POST',{})
 await expect.poll(async()=>{
  const live=await call('/runtime/'+slug+'/values?version='+draft.versionId)
  return [live.items.find((s:any)=>s.pointId===points[0])?.quality,live.items.find((s:any)=>s.pointId===points[1])?.quality]
 }).toEqual(['good','unknown'])
 await expect.poll(()=>page.evaluate(()=>(window as any).__multiTexts.includes('—')),{timeout:20_000}).toBe(true)
})
