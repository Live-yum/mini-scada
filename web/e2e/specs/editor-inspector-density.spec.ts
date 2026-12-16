import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('已保存绑定先显示摘要，参数按需展开且不会串到另一个图元',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(body===undefined?{}:{'X-CSRF-Token':rt.csrf,'Content-Type':'application/json'})},
   body:body===undefined?undefined:JSON.stringify(body)})
  const json=await r.json()
  expect(r.ok,JSON.stringify(json)).toBe(true)
  return json.data
 }
 const suffix=Date.now().toString(36)
 const conn=await api('/connections','POST',{name:'检查器样例-'+suffix,protocol:'simulator'})
 const pv=await api('/points','POST',{connectionId:conn.id,code:'SOURCE-'+suffix,name:'压力',type:'float64',
  historyMode:'off',scanMs:100,source:{kind:'constant',value:12}})
 const screen=await api('/screens','POST',{name:'检查器摘要验收',slug:'inspect-density-'+suffix,mode:'editable'})
 const draw=(id:string,x:number,suffix:string)=>({
  id,type:'text',layerId:'main',transform:[1,0,0,1,x,55],geometry:{width:120,height:32,text:id},
  style:{fontSize:20,fill:'#283748'},bindings:[{property:'text',op:'formatNumber',pointIds:[pv.id],params:{decimals:2,suffix}}],actions:[],
 })
 await api('/screens/'+screen.id+'/draft','PUT',{expectedVersion:screen.version,scene:{
  schemaVersion:1,mode:'editable',canvas:{width:600,height:400},layers:[{id:'main'}],assets:[],
  objects:[draw('gauge-a',45,' MPa'),draw('gauge-b',235,' kPa')],
 }})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#/screens/'+screen.id+'/edit')
 const row=(id:string)=>page.locator('.object-row[data-object-id="'+id+'"]')
 await row('gauge-a').click()
 await page.getByRole('tab',{name:'绑定概览',exact:true}).click()
 const list=page.getByRole('region',{name:'已保存绑定'})
 const summary=list.getByRole('button',{name:/formatNumber/})
 await expect(summary).toHaveAttribute('aria-expanded','false')
 await expect(list.locator('pre')).toHaveCount(0)
 await summary.focus()
 await page.keyboard.press('Enter')
 await expect(summary).toHaveAttribute('aria-expanded','true')
 await expect(list.locator('pre')).toContainText('MPa')
 await row('gauge-b').click()
 await expect(row('gauge-b')).toHaveAttribute('aria-pressed','true')
 await expect(summary).toHaveAttribute('aria-expanded','false')
 await expect(list.locator('pre')).toHaveCount(0)
 await summary.click()
 await expect(list.locator('pre')).toContainText('kPa')
 for(const width of [980,1280,1440]){
  await page.setViewportSize({width,height:820})
  await expect(summary).toBeVisible()
  const box=(await summary.boundingBox())!
  expect(box.x+box.width).toBeLessThanOrEqual(width)
 }
 await page.getByRole('tab',{name:'样式',exact:true}).click()
 const inspector=page.locator('.inspector-body')
 const x=inspector.locator('[data-editor-key="gauge-b:x"]')
 await expect(x).toHaveValue('235')
 expect((await x.boundingBox())!.height).toBeGreaterThanOrEqual(32)
 expect((await api('/screens/'+screen.id+'/draft')).scene.objects[1].bindings[0].params).toEqual({decimals:2,suffix:' kPa'})
})
