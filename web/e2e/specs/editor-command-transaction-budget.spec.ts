import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('常用图元事务及撤销重做不序列化 5000 图元草稿',async({page})=>{
 test.setTimeout(105_000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const response=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const result=await response.json();expect(response.ok,JSON.stringify(result).slice(0,200)).toBe(true);return result.data
 }
 const screen=await api('/screens','POST',{name:'命令事务预算',slug:'editor-command-budget-'+Date.now().toString(36),mode:'editable'})
 const path='/screens/'+screen.id
 const objects=Array.from({length:5000},(_,i)=>({id:'budget-'+i,type:'rect',layerId:'main',z:i,
  transform:[1,0,0,1,(i%100+1)*8,150+Math.floor(i/100)*6],
  geometry:{width:6,height:4},style:{fill:'#245976'},bindings:[],actions:[]}))
 await api(path+'/draft','PUT',{expectedVersion:screen.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:900,height:500},
  layers:[{id:'main',visible:true}],objects,assets:[]}})
 const before=(await api(path+'/draft')).scene
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 const canvas=page.locator('.editor-center canvas').first()
 await expect(canvas).toBeVisible({timeout:30_000})
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 await page.evaluate(()=>{
  const native=JSON.stringify
  let full=0
  JSON.stringify=function(value,...args){
   const scene=value?.scene??value
   if(Array.isArray(scene?.objects)&&scene.objects.length>=5000)full++
   return Reflect.apply(native,JSON,[value,...args])
  } as typeof JSON.stringify
  ;(window as any).stopCommandBudgetProbe=()=>{JSON.stringify=native;return full}
 })
 const tool=page.getByRole('toolbar',{name:'组态编辑工具条'})
 const button=(name:string)=>tool.getByRole('button',{name,exact:true})
 const selectFirst=()=>page.locator('button.object-row[title="budget-0"]').click()
 const x=page.locator('input[data-editor-key="budget-0:x"]')
 try{
  await selectFirst()
  await expect(x).toHaveValue('8')
  await x.fill('31')
  await x.press('Tab')
  await expect(button('撤销')).toBeEnabled()
  await button('撤销').click()
  await selectFirst()
  await expect(x).toHaveValue('8')
  await button('重做').click()
  await selectFirst()
  await expect(x).toHaveValue('31')
  await button('矩形').click()
  await page.locator('.placement-overlay').click()
  const selected=page.locator('button.object-row[aria-pressed="true"]')
  await expect(selected).toHaveCount(1)
  const appended=await selected.getAttribute('title')
  expect(appended).toMatch(/^[a-f0-9]{32}$/)
  const row=page.locator(`button.object-row[title="${appended}"]`)
  await page.getByRole('region',{name:'组态画布'}).focus()
  await page.keyboard.press('Delete')
  await expect(row).toHaveCount(0)
  await button('撤销').click()
  await expect(button('重做')).toBeEnabled()
  await button('重做').click()
  await expect(button('重做')).toBeDisabled()
 }finally{
  expect(await page.evaluate(()=>(window as any).stopCommandBudgetProbe())).toBe(0)
 }
 expect((await api(path)).version).toBe(screen.version+1)
 await page.getByRole('button',{name:'保存草稿',exact:true}).click()
 await expect.poll(async()=>(await api(path+'/draft')).scene.objects[0].transform[4]).toBe(31)
 const saved=(await api(path+'/draft')).scene
 expect(saved.objects).toHaveLength(5000)
 expect(saved.objects.slice(1)).toEqual(before.objects.slice(1))
 expect(saved.canvas).toEqual(before.canvas)
})
