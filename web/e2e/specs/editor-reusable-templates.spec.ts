import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('静态图元存为项目模板，跨画面插入、撤销、发布后可独立归档恢复',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(method==='GET'?{}:{'X-CSRF-Token':rt.csrf}),...(body===undefined?{}:{'Content-Type':'application/json'})},body:body===undefined?undefined:JSON.stringify(body)})
  const data=await r.json();expect(r.ok,JSON.stringify(data)).toBe(true);return data.data
 }
 const code=Date.now().toString(36), name='复用泵组'+code
 const mk=async(prefix:string,objects:any[])=>{
  const slug=prefix+'-'+code,s=await api('/screens','POST',{name:slug,slug,mode:'editable'})
  const url='/screens/'+s.id
  await api(url+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:320,height:220},
   layers:[{id:'main',visible:true}],objects,assets:[]}})
  return {url,slug}
 }
 const rect=(id:string,x:number,z:number)=>({id,type:'rect',layerId:'main',z,transform:[1,0,0,1,x,45],
  geometry:{width:55,height:44},style:{fill:'#295480'},bindings:[],actions:[]})
 const source=await mk('template-source',[rect('device-blue',63,1),rect('device-green',143,2)])
 const target=await mk('template-destination',[rect('existing',202,1)])
 const read=async(root:{url:string})=>(await api(root.url+'/draft')).scene.objects
 const initial=await read(source)
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 const editor=async(drawing:{url:string})=>{
  await page.goto(rt.baseURL+'/#'+drawing.url+'/edit')
  await expect(page.locator('.editor-center canvas').first()).toBeVisible()
 }
 const toggle=async()=>{
  await page.getByRole('tab',{name:'组件',exact:true}).click()
  await page.getByText('项目模板',{exact:true}).click()
 }
 const button=(label:string)=>page.getByRole('button',{name:label,exact:true})
 await editor(source)
 await page.locator('.object-row[data-object-id="device-blue"]').click()
 await page.locator('.object-row[data-object-id="device-green"]').click({modifiers:['Control']})
 await toggle()
 await button('保存所选为模板').click()
 await page.getByRole('textbox',{name:'模板名称'}).fill(name)
 await button('保存模板').click()
 await expect(button('插入 '+name)).toBeVisible()
 const meta=(await api('/component-templates')).items.find((item:any)=>item.name===name)
 expect(meta.objectCount).toBe(2)
 const detail=(await api('/component-templates/'+meta.id)).document
 expect(detail.objects.map((row:any)=>row.transform.slice(4))).toEqual([[0,0],[80,0]])
 for(const row of detail.objects){expect(row.id).toBeUndefined();expect(row.layerId).toBeUndefined();expect(row.bindings).toBeUndefined()}
 expect(await read(source)).toEqual(initial)
 await editor(target)
 await expect(page.locator('.object-row[data-object-id="existing"]')).toBeVisible()
 const projection=page.locator('.editor-center canvas').first(), original=await projection.elementHandle()
 await toggle()
 await button('插入 '+name).click()
 await expect(button('撤销')).toBeEnabled()
 expect(await projection.evaluate((el,start)=>el===start,original)).toBe(true)
 await button('撤销').click()
 await expect(button('重做')).toBeEnabled()
 await button('重做').click()
 if(await button('保存草稿').isEnabled())await button('保存草稿').click()
 await expect.poll(async()=>(await read(target)).length).toBe(3)
 const saved=await read(target)
 expect(saved.map((row:any)=>row.transform.slice(4))).toEqual([[202,45],[40,40],[120,40]])
 expect(saved.slice(1).every((row:any)=>/^[a-f0-9]{32}$/.test(row.id))).toBe(true)
 const info=await api(target.url)
 await api(target.url+'/publish','POST',{expectedVersion:info.version,confirmWarnings:true})
 await button('归档 '+name).click()
 await expect(button('插入 '+name)).toHaveCount(0)
 await button('已归档').click()
 await expect(button('恢复 '+name)).toBeVisible()
 await button('恢复 '+name).click()
 await button('可用').click()
 await expect(button('插入 '+name)).toBeVisible()
 expect(await read(target)).toEqual(saved)
 const token=await api(target.url+'/tokens','POST',{expiresInHours:1})
 await page.goto(rt.baseURL+'/view/'+target.slug+'#token='+token.token)
 await expect(page.getByRole('img',{name:'组态画面'}).locator('canvas').first()).toBeVisible()
})

test('项目模板按参数插入独立静态副本，取消、归档冲突与撤销均不改模板',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   'X-CSRF-Token':rt.csrf,'Content-Type':'application/json'},body:body===undefined?undefined:JSON.stringify(body)})
  const data=await r.json();expect(r.ok,JSON.stringify(data)).toBe(true);return data.data
 }
 const slug='instance-'+Date.now().toString(36)
 const name='副本参数'+slug
 const doc={schemaVersion:1,objects:[
  {type:'rect',name:'底板',transform:[1,0,0,1,0,0],geometry:{width:118,height:40},style:{fill:'#437495'}},
  {type:'text',name:'铭牌',transform:[1,0,0,1,5,4],geometry:{width:100,height:24,text:'水泵'},style:{fill:'#fff',fontSize:14}},
 ]}
 const saved=await api('/component-templates','POST',{name,document:doc})
 const path='/component-templates/'+saved.id
 const original=await api(path)
 const s=await api('/screens','POST',{name:slug,slug,mode:'editable'})
 const screen='/screens/'+s.id
 const read=async()=>(await api(screen+'/draft')).scene.objects
 await api(screen+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',
  canvas:{width:320,height:220},layers:[{id:'main',visible:true}],objects:[],assets:[]}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+screen+'/edit')
 await expect(page.locator('.editor-center canvas').first()).toBeVisible()
 const button=(label:string)=>page.getByRole('button',{name:label,exact:true})
 await page.getByRole('tab',{name:'组件',exact:true}).click()
 await page.getByText('项目模板',{exact:true}).click()
 const panel=page.getByRole('form',{name:'设置本次插入'})
 const open=async()=>{
  await button('设置参数 '+name).click()
  await expect(panel).toBeVisible()
  await expect(panel.getByLabel('副本文字')).toHaveCount(0)
  await panel.getByLabel('目标图元').selectOption('1')
  await expect(panel.getByLabel('副本文字')).toHaveValue('水泵')
 }
 await open()
 await panel.getByLabel('副本文字').fill('不应保存')
 await button('取消设置').click()
 expect(await read()).toEqual([])
 await open()
 await panel.getByLabel('填充颜色').fill('url(x)')
 await button('确认插入副本').click()
 await expect(page.getByRole('alert').filter({hasText:'十六进制颜色'})).toBeVisible()
 expect(await read()).toEqual([])
 await panel.getByLabel('填充颜色').fill('#cde012')
 await panel.getByLabel('副本文字').fill('水泵一号')
 await panel.getByLabel('不透明度').fill('0.75')
 await panel.getByLabel('粗体').check()
 await button('确认插入副本').click()
 await expect(panel).toBeHidden()
 if(await button('保存草稿').isEnabled())await button('保存草稿').click()
 await expect.poll(async()=>(await read()).length).toBe(2)
 await button('撤销').click()
 await expect(button('重做')).toBeEnabled()
 if(await button('保存草稿').isEnabled())await button('保存草稿').click()
 await expect.poll(async()=>await read()).toEqual([])
 await button('重做').click()
 await button('插入 '+name).click()
 if(await button('保存草稿').isEnabled())await button('保存草稿').click()
 await expect.poll(async()=>(await read()).length).toBe(4)
 const rows=await read()
 expect(new Set(rows.map((o:any)=>o.id)).size).toBe(4)
 expect(rows[1].geometry.text).toBe('水泵一号')
 expect(rows[1].style).toMatchObject({opacity:0.75,fontWeight:'bold',fill:'#cde012'})
 expect(rows[3].geometry.text).toBe('水泵')
 expect(rows[3].style.fill).toBe('#fff')
 expect((await api(path)).document).toEqual(original.document)
 await open()
 await api(path+'/archived','PUT',{archived:true,expectedVersion:original.version})
 await button('确认插入副本').click()
 await expect(page.getByRole('alert').filter({hasText:'模板已被归档'})).toBeVisible()
 expect(await read()).toEqual(rows)
 const info=await api(screen)
 await api(screen+'/publish','POST',{expectedVersion:info.version,confirmWarnings:true})
})
