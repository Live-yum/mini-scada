import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('风机布尔启停动态、停采回静态且尊重减弱动画偏好',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(method==='GET'?{}:{'X-CSRF-Token':rt.csrf}),...(body===undefined?{}:{'Content-Type':'application/json'})},
   body:body===undefined?undefined:JSON.stringify(body)})
  const data=await r.json();expect(r.ok,JSON.stringify(data)).toBe(true);return data.data
 }
 const slug='fan-spin-'+Date.now().toString(36)
 const s=await api('/screens','POST',{name:'风机持续旋转验收',slug,mode:'editable'})
 const root='/screens/'+s.id
 await api(root+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',
  canvas:{width:300,height:245,fit:'none'},layers:[{id:'main',visible:true}],assets:[],
  // The runtime fits visible content, not the authoring canvas. Keep an
  // explicit artboard so the fixed pixel probes below stay in world coordinates.
  objects:[{id:'artboard',type:'rect',layerId:'main',z:0,transform:[1,0,0,1,0,0],
   geometry:{width:300,height:245},style:{fill:'#ffffff'}}]}})
 const c=await api('/connections','POST',{name:slug,protocol:'simulator'})
 const point=await api('/points','POST',{connectionId:c.id,name:'叶轮运行仿真',code:slug,historyMode:'off',scanMs:100,type:'bool',source:{kind:'bool',value:true}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 page.on('dialog',dialog=>dialog.accept())
 await page.goto(rt.baseURL+'/#'+root+'/edit')
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 await page.getByRole('tab',{name:'组件',exact:true}).click()
 await page.getByRole('button',{name:'暖通设备',exact:true}).click()
 await page.locator('[data-catalog-key="fan"]').click()
 await page.locator('.zoom-readout').selectOption('100')
 await page.locator('.placement-overlay').click({position:{x:80,y:91}})
 const button=(name:string)=>page.getByRole('button',{name,exact:true})
 await button('保存草稿').click()
 await expect.poll(async()=>(await api(root+'/draft')).scene.objects.length).toBe(7)
 const current=(await api(root+'/draft')).scene.objects
 const rotor=current.find((o:any)=>o.name==='风机叶轮')
 expect(rotor).toBeTruthy()
 expect(rotor.geometry.points).toHaveLength(28)
 const row=page.locator('.object-row[data-object-id="'+rotor.id+'"]')
 const filter=page.getByRole('searchbox',{name:'查找图元'})
 await filter.fill('风机叶轮')
 await expect(row).toBeVisible()
 await row.click()
 await page.getByRole('tab',{name:'动画',exact:true}).click()
 const header=page.getByRole('button',{name:/持续旋转.*未绑定/})
 await header.click()
 await page.getByRole('button',{name:'到样式配置绑定',exact:true}).click()
 await expect(page.getByRole('tab',{name:'样式',exact:true})).toHaveAttribute('aria-selected','true')
 const panel=page.getByRole('dialog',{name:'数据绑定',exact:true})
 await panel.getByRole('button',{name:'测点选择',exact:true}).click()
 const picker=page.getByRole('dialog',{name:'点位选择',exact:true})
 await picker.getByText('默认分组',{exact:true}).click()
 await picker.getByText(slug,{exact:true}).click()
 await picker.getByText('叶轮运行仿真',{exact:true}).click()
 await picker.getByRole('button',{name:'确定',exact:true}).click()
 await panel.getByRole('button',{name:'确定',exact:true}).click()
 await button('保存草稿').click()
 await expect.poll(async()=>(await api(root+'/draft')).scene.objects.find((o:any)=>o.id===rotor.id)?.bindings[0]).toEqual({property:'spin',op:'bool',pointIds:[point.id]})
 const persisted=(await api(root+'/draft')).scene.objects
 expect(persisted.filter((o:any)=>o.id!==rotor.id)).toEqual(current.filter((o:any)=>o.id!==rotor.id))
 await api(root+'/publish','POST',{expectedVersion:(await api(root)).version,confirmWarnings:true})
 await page.goto(rt.baseURL+'/view/'+slug)
 const canvas=page.getByRole('img',{name:'组态画面'}).locator('canvas').first()
 await expect(canvas).toBeVisible()
 await expect(canvas).toHaveJSProperty('width',300)
 await expect(canvas).toHaveJSProperty('height',245)
 const rotorInk=()=>canvas.evaluate((el:HTMLCanvasElement)=>{
  const d=el.getContext('2d')!.getImageData(118,98,55,54).data
  return Array.from(d)
 })
 const quietInk=()=>canvas.evaluate((el:HTMLCanvasElement)=>Array.from(el.getContext('2d')!.getImageData(78,100,32,24).data))
 await expect.poll(async()=> (await quietInk()).some((v,i,data)=>i%4===3&&v>100&&data[i-3]<150)).toBe(true)
 const quiet=await quietInk()
 const unknown=await rotorInk()
 // A partial redraw can change antialiasing along the blade edges in Edge.
 // Limit the average error to <1% of a channel's range. Require 4x that
 // difference for motion and compare stationary frames and housing exactly.
 const difference=async(reference:number[])=>{
  const pixels=await rotorInk()
  return pixels.reduce((sum,v,i)=>sum+Math.abs(v-reference[i]),0)/pixels.length
 }
 await api('/connections/'+c.id+'/start','POST')
 await expect.poll(()=>difference(unknown)).toBeGreaterThan(10)
 const moving=await rotorInk()
 await expect.poll(()=>difference(moving)).toBeGreaterThan(10)
 expect(await quietInk()).toEqual(quiet)
 // Trigger Chromium's actual event/listener path with simulated hidden state.
 await page.evaluate(()=>{
  Object.defineProperty(document,'hidden',{configurable:true,value:true})
  document.dispatchEvent(new Event('visibilitychange'))
 })
 await page.waitForTimeout(120)
 const frozen=await rotorInk()
 await page.waitForTimeout(350)
 expect(await rotorInk()).toEqual(frozen)
 await page.evaluate(()=>{
  Reflect.deleteProperty(document,'hidden')
  document.dispatchEvent(new Event('visibilitychange'))
 })
 await expect.poll(()=>difference(frozen)).toBeGreaterThan(10)
 expect(await quietInk()).toEqual(quiet)
 await page.emulateMedia({reducedMotion:'reduce'})
 await expect.poll(()=>difference(unknown)).toBeLessThan(2.5)
 await page.waitForTimeout(350)
 expect(await difference(unknown)).toBeLessThan(2.5)
 await page.emulateMedia({reducedMotion:'no-preference'})
 await expect.poll(()=>difference(unknown)).toBeGreaterThan(10)
 await api('/connections/'+c.id+'/stop','POST')
 await expect.poll(()=>difference(unknown)).toBeLessThan(2.5)
 await page.waitForTimeout(300)
 expect(await difference(unknown)).toBeLessThan(2.5)
})
