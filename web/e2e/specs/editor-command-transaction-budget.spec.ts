import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('常用图元事务及撤销重做不序列化 5000 图元草稿，重载发布后只读像素与版本一致',async({page,browser})=>{
 test.setTimeout(150_000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const response=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const result=await response.json();expect(response.ok,method+' '+path+': '+response.status).toBe(true);return result.data
 }
 const slug='editor-command-budget-'+Date.now().toString(36)
 const screen=await api('/screens','POST',{name:'命令事务预算 '+slug,slug,mode:'editable'})
 const path='/screens/'+screen.id
 const objects=Array.from({length:5000},(_,i)=>({id:'budget-'+i,type:'rect',layerId:'main',z:i,
  transform:[1,0,0,1,(i%100+1)*8,150+Math.floor(i/100)*6],
  geometry:{width:6,height:4},style:{fill:i===0?'#a90830':'#245976'},bindings:[],actions:[]}))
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
 const selectFirst=()=>page.locator('button.object-row[data-object-id="budget-0"]').click()
 const x=page.locator('input[data-editor-key="budget-0:x"]')
 try{
  await selectFirst()
  await expect(x).toHaveValue('8')
  await x.fill('821')
  await x.press('Tab')
  await expect(button('撤销')).toBeEnabled()
  await button('撤销').click()
  await selectFirst()
  await expect(x).toHaveValue('8')
  await button('重做').click()
  await selectFirst()
  await expect(x).toHaveValue('821')
  await button('矩形').click()
  await page.locator('.placement-overlay').click()
  const selected=page.locator('button.object-row[aria-pressed="true"]')
  await expect(selected).toHaveCount(1)
  const appended=await selected.getAttribute('data-object-id')
  expect(appended).toMatch(/^[a-f0-9]{32}$/)
  await expect(selected).toHaveAccessibleName(/矩形/)
  await expect(selected).not.toHaveAttribute('title',appended!)
  const row=page.locator(`button.object-row[data-object-id="${appended}"]`)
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
 await expect.poll(async()=>(await api(path+'/draft')).scene.objects[0].transform[4]).toBe(821)
 const draft=await api(path+'/draft')
 const saved=draft.scene
 expect(saved.objects).toHaveLength(5000)
 expect(saved.objects.slice(1)).toEqual(before.objects.slice(1))
 expect(saved.canvas).toEqual(before.canvas)
 expect(saved.objects[0]).toEqual({...before.objects[0],transform:[1,0,0,1,821,150]})
 const startReload=Date.now()
 await page.reload()
 await expect(canvas).toBeVisible({timeout:30_000})
 await selectFirst()
 await expect(x).toHaveValue('821')
 const reloadMs=Date.now()-startReload
 // 5,000 glyphs should not become 10,000 SVG children. Ensure the last
 // row is actually present as well as the moved first object.
 await page.getByRole('tab',{name:'鹰眼',exact:true}).click()
 const mini=page.getByRole('img',{name:'画面鹰眼预览'})
 await expect(mini.locator('canvas')).toHaveCount(1)
 const inspect=()=>mini.locator('canvas').evaluate((canvas:HTMLCanvasElement)=>{
  const {width:w,height:h}=canvas
  const pixels=canvas.getContext('2d')!.getImageData(0,0,w,h).data
  function ink(x:number,y:number,r:number,g:number,b:number){
   const cx=Math.floor(x*w/900),cy=Math.floor(y*h/500)
   for(let i=cy-1;i<=cy+1;i++)for(let j=cx-1;j<=cx+1;j++){
    const p=(i*w+j)*4
    if(pixels[p+3]>=60&&Math.abs(pixels[p]-r)<6&&Math.abs(pixels[p+1]-g)<6&&Math.abs(pixels[p+2]-b)<6)return true
   }
   return false
  }
  return {last:ink(803,446,36,89,118),moved:ink(824,152,169,8,48),old:ink(11,152,169,8,48)}
 })
 await expect.poll(inspect).toEqual({last:true,moved:true,old:false})
 const elements=await mini.locator('*').count()
 expect(elements).toBeLessThan(12)
 console.log('[leafer-minimap]',JSON.stringify({objects:5000,elements}))
 const publish=page.getByRole('button',{name:'发布草稿',exact:true})
 const warnings:string[]=[]
 page.on('dialog',async dialog=>{
  warnings.push(dialog.message())
  if(dialog.type()==='confirm'&&dialog.message().includes('图元未绑定测点或动作（5000 条）'))await dialog.accept()
  else await dialog.dismiss()
 })
 const startPublish=Date.now()
 await publish.click()
 await expect(page.getByText('已发布保存的草稿',{exact:true})).toBeVisible({timeout:30_000})
 const publishMs=Date.now()-startPublish
 expect(warnings).toHaveLength(1)
 expect(warnings[0].length).toBeLessThan(500)
 const published=await api(path)
 expect(published.publishedVersionId).toBe(draft.versionId)
 expect(published.version).toBe(draft.screenVersion+1)
 // A separate, unauthenticated browser context must use the read-only view.
 // The only red object moved past the right edge of the blue grid. Sample
 // the actual pixel buffer, rather than inferring the render from the API.
 const shared=await api(path+'/tokens','POST',{expiresInHours:1})
 const viewer=await browser.newContext({viewport:{width:1366,height:768},deviceScaleFactor:1})
 try{
  const live=await viewer.newPage()
  const received=live.waitForResponse(r=>new URL(r.url()).pathname==='/api/v1/runtime/'+slug+'/scene')
  const startView=Date.now()
  await live.goto(rt.baseURL+'/view/'+slug+'#token='+shared.token)
  const response=await received
  expect(response.status()).toBe(200)
  expect(response.headers()['x-scene-version']).toBe(draft.versionId)
  const scene=(await response.json()).data
  expect(scene.objects).toHaveLength(5000)
  expect(scene.objects).toEqual(saved.objects)
  await expect(live.locator('.app-shell,.scene-editor')).toHaveCount(0)
  const painted=live.getByRole('img',{name:'组态画面'}).locator('canvas').first()
  await expect(painted).toBeVisible({timeout:30_000})
  const read=()=>painted.evaluate((el:HTMLCanvasElement)=>{
   const {width:w,height:h}=el
   if(!w||!h)return false
   const bytes=el.getContext('2d')!.getImageData(0,0,w,h).data
   let red=0,blue=0,first=w,last=-1
   for(let i=0;i<bytes.length;i+=4){
    if(bytes[i+3]!==255)continue
    if(bytes[i]===169&&bytes[i+1]===8&&bytes[i+2]===48){
     red++
     first=Math.min(first,(i/4)%w)
    }
    if(bytes[i]===36&&bytes[i+1]===89&&bytes[i+2]===118){
     blue++
     last=Math.max(last,(i/4)%w)
    }
   }
   return blue>=5_000&&red>=4&&first>last
  })
  await expect.poll(read,{timeout:20_000}).toBe(true)
  console.log('[editor-5000] '+JSON.stringify({objects:scene.objects.length,reloadMs,publishMs,openThroughPixelCheckMs:Date.now()-startView}))
 }finally{await viewer.close()}
})
