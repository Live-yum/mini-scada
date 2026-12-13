import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('5000 图元画面设置只记录画布字段，保存和撤销不改对象',async({page})=>{
 test.setTimeout(95_000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const response=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const result=await response.json();expect(response.ok,JSON.stringify(result)).toBe(true);return result.data
 }
 const screen=await api('/screens','POST',{name:'画布字段历史验收',slug:'canvas-field-'+Date.now().toString(36),mode:'editable'})
 const path='/screens/'+screen.id
 const objects=Array.from({length:5000},(_,i)=>({id:'canvas-field-'+i,type:'rect',layerId:'main',z:i,transform:[1,0,0,1,i%100*8,110+Math.floor(i/100)*6],
  geometry:{width:6,height:4},style:{fill:'#245976'},bindings:[],actions:[]}))
 await api(path+'/draft','PUT',{expectedVersion:screen.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:900,height:460,background:'#22446688'},
  layers:[{id:'main',visible:true}],objects,assets:[]}})
 const read=async()=>(await api(path+'/draft')).scene
 const before=await read()
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 await expect(page.locator('.editor-center canvas').first()).toBeVisible()
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 await page.evaluate(()=>{
  const stringify=JSON.stringify
  let full=0
  JSON.stringify=function(value,...args){
   if(Array.isArray(value?.objects)&&value.objects.length>=5000)full++
   return Reflect.apply(stringify,JSON,[value,...args])
  } as typeof JSON.stringify
  ;(window as any).endCanvasFieldProbe=()=>{JSON.stringify=stringify;return full}
 })
 const undo=page.getByRole('toolbar',{name:'组态编辑工具条'}).getByRole('button',{name:'撤销',exact:true})
 try{
  await page.getByRole('button',{name:'画面设置',exact:true}).click()
  const modal=page.getByRole('dialog',{name:'画面设置',exact:true})
  await modal.getByRole('spinbutton',{name:'画布宽度',exact:true}).fill('940')
  await modal.getByRole('button',{name:'应用',exact:true}).click()
  await expect(modal).toHaveCount(0)
  await expect(undo).toBeEnabled()
 }finally{
  expect(await page.evaluate(()=>(window as any).endCanvasFieldProbe())).toBe(0)
 }
 const save=async(width:number)=>{
  await page.getByRole('button',{name:'保存草稿',exact:true}).click()
  await expect.poll(async()=>(await read()).canvas.width).toBe(width)
  return read()
 }
 const updated=await save(940)
 expect(updated.canvas.background).toBe('#22446688')
 expect(updated.objects).toEqual(before.objects)
 expect(updated.assets).toEqual(before.assets)
 await undo.click()
 expect(await save(900)).toEqual(before)
 const redo=page.getByRole('toolbar',{name:'组态编辑工具条'}).getByRole('button',{name:'重做',exact:true})
 await redo.click()
 expect(await save(940)).toEqual(updated)
})
