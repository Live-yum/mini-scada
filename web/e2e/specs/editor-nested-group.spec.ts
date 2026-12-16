import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('三层组合可逐层建立，子图元编辑和解组保存保留坐标及父级',async({page})=>{
 test.setTimeout(90_000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const data=await r.json();expect(r.ok,JSON.stringify(data).slice(0,200)).toBe(true);return data.data
 }
 const screen=await api('/screens','POST',{name:'三层组合',slug:'nested-group-'+Date.now().toString(36),mode:'editable'})
 const path='/screens/'+screen.id
 const objects=Array.from({length:4},(_,i)=>({id:'nested-leaf-'+i,type:'rect',z:i,layerId:'main',
  transform:[1,0,0,1,35+i*75,60],geometry:{width:45,height:28},style:{fill:'#294b66'},bindings:[],actions:[]}))
 await api(path+'/draft','PUT',{expectedVersion:screen.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:450,height:300},
  layers:[{id:'main'}],assets:[],objects}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 await expect(page.locator('.editor-center canvas').first()).toBeVisible({timeout:30_000})
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 await page.getByRole('tab',{name:'列表',exact:true}).click()
 const button=(name:string)=>page.getByRole('button',{name,exact:true})
 const row=(id:string)=>page.locator(`button.object-row[data-object-id="${id}"]`)
 const read=async()=>(await api(path+'/draft')).scene.objects
 const save=async(n:number)=>{
  await button('保存草稿').click()
  await expect.poll(async()=>(await read()).length).toBe(n)
  return read()
 }
 const menu=async(name:string)=>{
  await page.locator('.editor-tools summary').filter({hasText:/^编辑$/}).click()
  await button(name).click()
 }
 const addGroup=async(first:string,second:string,n:number)=>{
  await row(first).click()
  await row(second).click({modifiers:['Control']})
  await menu('组合')
  const state=await save(n)
  expect(state.at(-1).type).toBe('group')
  return state.at(-1).id
 }
 const a=await addGroup('nested-leaf-0','nested-leaf-1',5)
 const b=await addGroup(a,'nested-leaf-2',6)
 const c=await addGroup(b,'nested-leaf-3',7)
 const lookup=(rows:any[],id:string)=>rows.find(o=>o.id===id)
 const grouped=await read()
 expect(lookup(grouped,'nested-leaf-0').parentId).toBe(a)
 expect(lookup(grouped,a).parentId).toBe(b)
 expect(lookup(grouped,b).parentId).toBe(c)
 expect(grouped.slice(0,4).map((o:any)=>o.transform)).toEqual(objects.map(o=>o.transform))
 await row(c).click()
 await menu('复制')
 await menu('粘贴')
 const doubled=await save(14)
 const copies=doubled.slice(7),copyIds=new Set(copies.map((object:any)=>object.id))
 const copiedRoot=copies.find((object:any)=>object.type==='group'&&!object.parentId)
 expect(copiedRoot).toBeTruthy()
 expect(copies.filter((o:any)=>o.parentId)).toHaveLength(6)
 for(const object of copies)if(object.parentId)expect(copyIds.has(object.parentId)).toBe(true)
 await row(copiedRoot.id).click()
 await page.getByRole('region',{name:'组态画布'}).focus()
 await page.keyboard.press('Delete')
 expect(await save(7)).toEqual(grouped)
 await row('nested-leaf-0').click()
 const x=page.locator('input[data-editor-key="nested-leaf-0:x"]')
 await expect(x).toHaveValue('35')
 await x.fill('49')
 await x.press('Tab')
 await button('保存草稿').click()
 await expect.poll(async()=>lookup(await read(),'nested-leaf-0').transform[4]).toBe(49)
 await row(a).click()
 await menu('解组')
 const released=await save(6)
 expect(lookup(released,'nested-leaf-0').parentId).toBe(b)
 expect(lookup(released,'nested-leaf-0').transform).toEqual([1,0,0,1,49,60])
 expect(lookup(released,b).parentId).toBe(c)
 const saved=(await api(path+'/draft')).versionId
 expect(saved).toBeTruthy()
 await api(path+'/publish','POST',{expectedVersion:(await api(path)).version,confirmWarnings:true})
 await expect.poll(async()=>(await api(path)).publishedVersionId).toBe(saved)
 const runtime=await api('/runtime/'+screen.slug+'/scene')
 expect(lookup(runtime.objects,'nested-leaf-0').parentId).toBe(b)
 expect(lookup(runtime.objects,'nested-leaf-0').transform[4]).toBe(49)
})
