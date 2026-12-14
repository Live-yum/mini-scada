import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('画布右键保留多选并支持层级、复制粘贴和撤销',async({page})=>{
 test.setTimeout(25000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const data=await r.json();expect(r.ok,JSON.stringify(data)).toBe(true);return data.data
 }
 const s=await api('/screens','POST',{name:'右键菜单验收',slug:'menu-'+Date.now().toString(36),mode:'editable'})
 const root='/screens/'+s.id
 const objects=Array.from({length:2},(_,i)=>({id:'leaf-'+i,type:'rect',layerId:'main',z:i,
   transform:[1,0,0,1,20+i*120,20],
   geometry:{width:90,height:80},style:{fill:'#246586'},bindings:[],actions:[]}))
 await api(root+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:320,height:260},
  layers:[{id:'main',visible:true}],objects,assets:[]}})


 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+root+'/edit')
 const canvas=page.locator('.canvas-sizer')
 await expect(canvas.locator('canvas').first()).toBeVisible()
 await expect(canvas).toBeVisible()
 const menu=page.getByRole('menu',{name:'画布操作'})
 const item=(name:string)=>menu.getByRole('menuitem',{name:new RegExp('^'+name+'( |$)')})
 const right=async(x:number)=>{
  await canvas.click({button:'right',position:{x,y:45}})
  await expect(menu).toBeInViewport({ratio:1})
 }
 await canvas.click({position:{x:45,y:45}})
 for(const position of [{x:65,y:60},{x:20,y:20}]){
  await canvas.click({button:'right',position})
  await expect(item('复制')).toBeVisible()
  await page.keyboard.press('Escape')
 }
 await right(45)
 await expect(item('置顶')).toBeVisible()
 await item('置顶').click()
 await right(45)
 await item('锁定').click()
 await right(45)
 await expect(item('删除')).toBeDisabled()
 await item('解锁').click()
 await expect(menu).toBeHidden()
 await right(45)
 await page.keyboard.press('Control+c')
 await expect(menu).toBeHidden()
 await right(290)
 await expect(item('删除')).toHaveCount(0)
 await item('粘贴').click()
 const rows=page.locator('.object-row')
 await expect(rows).toHaveCount(3)
 await page.keyboard.press('Control+z')
 await expect(rows).toHaveCount(2)
 await canvas.click({position:{x:45,y:45}})
 await canvas.click({position:{x:165,y:45},modifiers:['Control']})
 await right(45)
 await expect(item('组合')).toBeVisible()
 await item('删除').click()
 await expect(rows).toHaveCount(0)
 await page.keyboard.press('Control+z')
 await expect(rows).toHaveCount(2)
 await right(165)
 await page.keyboard.press('Escape')
 await expect(menu).toBeHidden()
 await page.keyboard.press('Shift+F10')
 await expect(item('数据绑定')).toBeVisible()
 await item('数据绑定').click()
 await expect(page.getByRole('tab',{name:'数据绑定'})).toHaveAttribute('aria-selected','true')
})
