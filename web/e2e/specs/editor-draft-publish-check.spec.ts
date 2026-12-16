import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('预先检查已保存草稿，分页定位图元且不触发发布',async({page},info)=>{
 test.setTimeout(75_000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const result=await r.json();expect(r.ok,JSON.stringify(result)).toBe(true);return result.data
 }
 const id=(await api('/screens','POST',{name:'可定位的发布检查',slug:'read-only-check-'+Date.now().toString(36),mode:'editable'})).id
 const path='/screens/'+id
 const base={schemaVersion:1,mode:'editable',canvas:{width:800,height:500},layers:[{id:'main'}],assets:[]}
 await api(path+'/draft','PUT',{expectedVersion:1,scene:{...base,objects:[]}})
 await api(path+'/publish','POST',{expectedVersion:2})
 const previous=await api(path)
 const objects=Array.from({length:43},(_,i)=>({id:'preflight-object-'+i,type:'rect',layerId:'main',transform:[1,0,0,1,15+i*12,80],geometry:{width:10,height:14},style:{fill:'#226688'},bindings:[],actions:[]}))
 const placeholder={id:'review-placeholder',type:'placeholder',layerId:'main',transform:[1,0,0,1,10,100],geometry:{},style:{},bindings:[],actions:[]}
 await api(path+'/draft','PUT',{expectedVersion:previous.version,scene:{...base,objects:[...objects,placeholder]}})
 const draft=await api(path)
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 let checkRequests=0,publishAttempts=0
 page.on('request',r=>{
  const url=new URL(r.url())
  if(url.pathname==='/api/v1'+path+'/publish-check'&&url.searchParams.get('expectedVersion')===String(draft.version))checkRequests++
  if(url.pathname==='/api/v1'+path+'/publish'&&r.method()==='POST')publishAttempts++
 })
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 const trigger=page.getByRole('button',{name:'发布检查',exact:true})
 await expect(trigger).toBeEnabled()
 await trigger.focus()
 await page.keyboard.press('Enter')
 const dialog=page.getByRole('dialog',{name:'发布检查',exact:true})
 await expect(dialog).toBeVisible()
 await expect(dialog.getByRole('button',{name:'关闭发布检查',exact:true})).toBeFocused()
 await expect(dialog.getByText('可定位的发布检查 · 草稿 v'+draft.version,{exact:true})).toBeVisible()
 const findings=dialog.getByRole('list',{name:'发布检查结果'}).getByRole('listitem')
 await expect(findings).toHaveCount(20)
 await expect(dialog.getByText('待复核 1 项 · 未绑定 43 项',{exact:true})).toBeVisible()
 await expect(findings.first().getByRole('button',{name:'定位图元 review-placeholder',exact:true})).toBeVisible()
 await dialog.getByRole('combobox',{name:'警告类型',exact:true}).selectOption('UNBOUND_OBJECT')
 const pager=dialog.getByRole('navigation',{name:'发布检查分页'})
 await pager.getByRole('button',{name:'下一页',exact:true}).click()
 await pager.getByRole('button',{name:'下一页',exact:true}).click()
 await expect(dialog.getByRole('list',{name:'发布检查结果'}).getByRole('listitem')).toHaveCount(3)
 if(process.env.SCADA_CAPTURE_PUBLISH_CHECK==='1') await page.screenshot({path:info.outputPath('publish-check.png')})
 await dialog.getByRole('button',{name:'定位图元 preflight-object-41',exact:true}).click()
 await expect(dialog).toHaveCount(0)
 const selected=page.locator('button.object-row[data-object-id="preflight-object-41"]')
 await expect(selected).toHaveAttribute('aria-pressed','true')
 expect(checkRequests).toBe(1)
 expect(publishAttempts).toBe(0)
 const after=await api(path)
 expect(after.version).toBe(draft.version)
 expect(after.draftVersionId).toBe(draft.draftVersionId)
 expect(after.publishedVersionId).toBe(previous.publishedVersionId)
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 await page.getByRole('toolbar',{name:'组态编辑工具条'}).getByRole('button',{name:'矩形',exact:true}).click()
 await page.locator('.placement-overlay').click()
 await expect(trigger).toBeDisabled()
 expect(checkRequests).toBe(1)
 expect(publishAttempts).toBe(0)
})
