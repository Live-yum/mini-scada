import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('大图发布复核优先显示来源与占位图元，取消不会替换当前发布版本', async({page})=>{
 test.setTimeout(90_000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const response=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const result=await response.json()
  expect(response.ok,JSON.stringify(result)).toBe(true)
  return result.data
 }
 const screen=await api('/screens','POST',{name:'大图发布复核',slug:'compact-publish-'+Date.now().toString(36),mode:'editable'})
 const path='/screens/'+screen.id
 const basic={schemaVersion:1,mode:'editable',canvas:{width:800,height:500},layers:[{id:'main',visible:true}],assets:[]}
 await api(path+'/draft','PUT',{expectedVersion:screen.version,scene:{...basic,objects:[]}})
 const draft0=await api(path+'/draft')
 await api(path+'/publish','POST',{expectedVersion:draft0.screenVersion})
 const published=await api(path)
 const objects=Array.from({length:5000},(_,i)=>({id:'shape-'+i,type:'rect',layerId:'main',z:i,
  transform:[1,0,0,1,i%100*8,Math.floor(i/100)*9],geometry:{width:6,height:4},style:{fill:'#245976'},bindings:[],actions:[]}))
 const placeholder={id:'sample-placeholder',type:'placeholder',layerId:'main',z:5000,transform:[1,0,0,1,30,40],geometry:{},style:{},bindings:[],actions:[]}
 const compat={mgpImport:{schemaVersion:1,sourceSha256:'a'.repeat(64),converterVersion:'synthetic-test',requiresReview:true,mode:'editable'}}
 await api(path+'/draft','PUT',{expectedVersion:published.version,scene:{...basic,compat,objects:[...objects,placeholder]}})
 const target=await api(path+'/draft')
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 const publish=page.getByRole('button',{name:'发布草稿',exact:true})
 await expect(publish).toBeEnabled()
 const warnings: string[]=[]
 page.on('dialog',async dialog=>{
  warnings.push(dialog.message())
  if(warnings.length===1) await dialog.dismiss()
  else await dialog.accept()
 })
 await publish.click()
 await expect.poll(()=>warnings.length).toBe(1)
 await expect(publish).toBeEnabled()
 expect(warnings[0]).toMatch(/MGP 转换来源[\s\S]*占位图元[\s\S]*图元 sample-placeholder/)
 expect(warnings[0]).toContain('图元未绑定测点或动作（5000 条）')
 expect(warnings[0].length).toBeLessThan(500)
 const unchanged=await api(path)
 expect(unchanged.publishedVersionId).toBe(draft0.versionId)
 expect(unchanged.version).toBe(target.screenVersion)
 await publish.click()
 await expect(page.getByText('已发布保存的草稿',{exact:true})).toBeVisible()
 expect(warnings).toEqual([warnings[0],warnings[0]])
 const next=await api(path)
 expect(next.publishedVersionId).toBe(target.versionId)
 expect(next.version).toBe(target.screenVersion+1)
})
