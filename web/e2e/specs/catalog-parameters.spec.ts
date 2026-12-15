import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('按位号和比例插入原生组件，复用图库默认值且支持撤销和保存发布',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const payload=await r.json();expect(r.ok,JSON.stringify(payload)).toBe(true);return payload.data
 }
 const s=await api('/screens','POST',{name:'组件参数化验收',slug:'catalog-parameters-'+Date.now().toString(36),mode:'editable'})
 const path='/screens/'+s.id
 await api(path+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',
  canvas:{width:800,height:650},layers:[{id:'main',visible:true}],objects:[],assets:[]}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 await expect(page.locator('.scada-editor-bar .editor-state')).toHaveText('有草稿')
 await page.getByRole('tab',{name:'组件',exact:true}).click()
 await page.getByRole('button',{name:'暖通设备',exact:true}).click()
 const open=page.getByRole('button',{name:'按参数插入组件',exact:true})
 await open.click()
 const modal=page.getByRole('dialog',{name:'按参数插入组件',exact:true})
 await expect(modal.getByRole('combobox',{name:'模板',exact:true})).toHaveValue('fan')
 await expect(modal.getByRole('textbox',{name:'位号',exact:true})).toHaveAttribute('placeholder','FAN-101')
 const image=modal.locator('.template-preview canvas')
 const readPreview=()=>image.evaluate((canvas:HTMLCanvasElement)=>{
  const {width,height}=canvas
  const pixels=canvas.getContext('2d')!.getImageData(0,0,width,height).data
  let ink=0,hash=0
  for(let i=0;i<pixels.length;i+=4){
   if(!pixels[i+3])continue
   ink++
   hash=(Math.imul(hash,31)+pixels[i]+i+pixels[i+3])>>>0
  }
  return {ink,hash}
 })
 await expect(image).toBeVisible()
 await expect.poll(async()=>(await readPreview()).ink).toBeGreaterThan(100)
 const initial=await readPreview()
 const ratio=modal.getByRole('spinbutton',{name:'比例 (%)',exact:true})
 await ratio.fill('900')
 await modal.getByRole('button',{name:'插入组件',exact:true}).click()
 await expect(modal.getByRole('alert')).toContainText('25 至 300')
 expect((await api(path+'/draft')).scene.objects).toHaveLength(0)
 await ratio.fill('150')
 await modal.getByRole('textbox',{name:'位号',exact:true}).fill('FAN-201 北侧')
 await expect.poll(async()=>{
  const current=await readPreview()
  return current.ink>100&&current.hash!==initial.hash
 }).toBe(true)
 await modal.getByRole('button',{name:'插入组件',exact:true}).click()
 await expect(modal).toHaveCount(0)
 await expect(open).toBeFocused()
 const status=page.locator('.editor-status')
 await expect(status).toContainText('图元 6')
 await page.getByRole('button',{name:'撤销',exact:true}).click()
 await expect(status).toContainText('图元 0')
 await page.getByRole('button',{name:'重做',exact:true}).click()
 await expect(status).toContainText('图元 6')
 await page.locator('[data-catalog-key="fan"]').click()
 await page.locator('.placement-overlay').click()
 await expect(status).toContainText('图元 12')
 await page.getByRole('button',{name:'保存草稿',exact:true}).click()
 await expect.poll(async()=>(await api(path+'/draft')).scene.objects.length).toBe(12)
 const saved=(await api(path+'/draft')).scene.objects
 expect(saved[2].geometry.width).toBe(102)
 expect(saved[8].geometry.width).toBe(68)
 expect(saved.filter((o:any)=>o.type==='text').map((o:any)=>o.geometry.text)).toEqual(['FAN-201 北侧','FAN-101'])
 expect(saved.every((o:any)=>o.bindings.length===0&&o.actions.length===0)).toBe(true)
 await api(path+'/publish','POST',{expectedVersion:(await api(path)).version,confirmWarnings:true})
 await page.goto(rt.baseURL+'/view/'+s.slug)
 await expect(page.getByRole('img',{name:'组态画面'}).locator('canvas')).toBeVisible()
})
