import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('5000 图元里重复使用已上传图片只新增一个图元，保留资源和画布',async({page})=>{
 test.setTimeout(100_000)
 const rt=loadRuntime()
 const headers={Origin:rt.baseURL,Cookie:'session='+rt.session,'X-CSRF-Token':rt.csrf}
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{...headers,...(body===undefined?{}:{'Content-Type':'application/json'})},
   body:body===undefined?undefined:JSON.stringify(body)})
  const data=await r.json();expect(r.ok,JSON.stringify(data)).toBe(true);return data.data
 }
 const s=await api('/screens','POST',{name:'大图资源重复插入',slug:'resource-append-'+Date.now().toString(36),mode:'editable'})
 const path='/screens/'+s.id
 const png=Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAQAAAAECAIAAAAmkwkpAAAAFElEQVR4nGPkORbIAANMDEgANwcAOZUBK/PZrRsAAAAASUVORK5CYII=','base64')
 const form=new FormData()
 form.set('file',new Blob([png],{type:'image/png'}),'resource-fixture.png')
 const upload=await fetch(rt.baseURL+'/api/v1'+path+'/assets',{method:'POST',body:form,headers})
 expect(upload.ok).toBe(true)
 const {data:image}=await upload.json()
 const declared={hash:image.hash,mime:image.mime,kind:'image'}
 const id='image-'+image.hash.slice(0,12)
 const existing={id,type:'image',layerId:'main',transform:[1,0,0,1,8,8],geometry:{width:32,height:32,assetHash:image.hash},style:{},bindings:[],actions:[]}
 const rectangles=Array.from({length:4999},(_,i)=>({id:'existing-'+i,type:'rect',layerId:'main',z:i,
  transform:[1,0,0,1,i%100*8,100+Math.floor(i/100)*6],geometry:{width:7,height:5},style:{fill:'#245976'},bindings:[],actions:[]}))
 await api(path+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:900,height:450},
  layers:[{id:'main',visible:true}],objects:[existing,...rectangles],assets:[declared]}})
 const read=async()=>(await api(path+'/draft')).scene
 const before=await read()
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 const canvas=page.locator('.editor-center canvas').first()
 await expect(canvas).toBeVisible()
 const original=await canvas.elementHandle()
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 const resources=page.getByRole('complementary',{name:'资源面板'})
 await resources.getByRole('tab',{name:'资源',exact:true}).click()
 const insert=resources.getByRole('button',{name:'插入图片',exact:true})
 await expect(insert).toBeEnabled()
 await page.evaluate(()=>{
  const stringify=JSON.stringify,counts={fullSnapshots:0}
  JSON.stringify=function(value,...args){
   if(Array.isArray(value?.objects)&&value.objects.length>=5000)counts.fullSnapshots++
   return Reflect.apply(stringify,JSON,[value,...args])
  } as typeof JSON.stringify
  ;(window as any).endResourceAppendProbe=()=>{JSON.stringify=stringify;return counts}
 })
 const toolbar=page.getByRole('toolbar',{name:'组态编辑工具条'})
 try{
  await insert.click()
  await page.locator('.placement-overlay').click()
  await expect(toolbar.getByRole('button',{name:'撤销',exact:true})).toBeEnabled()
 }finally{
  const counts=await page.evaluate(()=>(window as any).endResourceAppendProbe())
  expect(counts.fullSnapshots).toBe(0)
 }
 expect(await canvas.evaluate((node,old)=>node===old,original)).toBe(true)
 const save=page.getByRole('button',{name:'保存草稿',exact:true})
 const saveAndRead=async(expected:number)=>{
  await save.click()
  await expect.poll(async()=>(await read()).objects.length).toBe(expected)
  return read()
 }
 const after=await saveAndRead(5001)
 expect(after.assets).toEqual(before.assets)
 expect(after.objects.slice(0,5000)).toEqual(before.objects)
 expect(after.objects.at(-1)).toMatchObject({id:id+'-2',type:'image',geometry:{assetHash:image.hash}})
 await toolbar.getByRole('button',{name:'撤销',exact:true}).click()
 expect(await saveAndRead(5000)).toEqual(before)
 await toolbar.getByRole('button',{name:'重做',exact:true}).click()
 expect(await saveAndRead(5001)).toEqual(after)
})
