import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('打开已有 5000 图元草稿不生成 JSON，高级编辑时才显示',async({page})=>{
 test.setTimeout(95_000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const response=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const result=await response.json();expect(response.ok,JSON.stringify(result)).toBe(true);return result.data
 }
 const screen=await api('/screens','POST',{name:'延后创建草稿 JSON',slug:'lazy-editor-open-'+Date.now().toString(36),mode:'editable'})
 const path='/screens/'+screen.id
 const objects=Array.from({length:5000},(_,i)=>({id:'lazy-open-'+i,type:'rect',layerId:'main',z:i,transform:[1,0,0,1,i%100*8,110+Math.floor(i/100)*6],
  geometry:{width:6,height:4},style:{fill:'#245976'},bindings:[],actions:[]}))
 await api(path+'/draft','PUT',{expectedVersion:screen.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:900,height:460},
  layers:[{id:'main',visible:true}],objects,assets:[]}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.addInitScript(()=>{
  const stringify=JSON.stringify
  const stats={compact:0,pretty:0}
  JSON.stringify=function(value,...args){
   if(Array.isArray(value?.objects)&&value.objects.length>=5000)stats[args[1]?'pretty':'compact']++
   return Reflect.apply(stringify,JSON,[value,...args])
  } as typeof JSON.stringify
  ;(window as any).readOpenSceneStats=()=>({...stats})
 })
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 await expect(page.locator('.editor-center canvas').first()).toBeVisible()
 const stats=()=>page.evaluate(()=>(window as any).readOpenSceneStats())
 expect(await stats()).toEqual({compact:0,pretty:0})
 const advanced=page.getByRole('button',{name:'高级 JSON',exact:true})
 const canvas=page.locator('.editor-center canvas').first()
 const original=await canvas.elementHandle()
 const before=await canvas.boundingBox()
 const measure=async()=>{
  return advanced.evaluate(async el=>{
   const start=performance.now()
   const opening=el.getAttribute('aria-expanded')==='false'
   el.click()
   if (opening) {
    // Include the lazy chunk load and wait for visible document content.
    while (!document.querySelector('.cm-line')?.textContent && performance.now()-start<5000)
      await new Promise(resolve=>requestAnimationFrame(resolve))
   }
   await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)))
   return Math.round(performance.now()-start)
  })
 }
 const open=await measure()
 const source=page.getByRole('textbox',{name:'Scene JSON',exact:true})
 await expect(source).toBeVisible()
 expect(await canvas.boundingBox()).toEqual(before)
 expect(await page.locator('.cm-line').count()).toBeLessThan(500)
 const close=await measure()
 await expect(source).toHaveCount(0)
 const reopen=await measure()
 await expect(source).toBeVisible()
 console.log('Scene JSON click to rendered text (ms)',{open,close,reopen})
 expect(await canvas.evaluate((node,previous)=>node===previous,original)).toBe(true)
 await source.press('Control+End')
 await expect(source).toContainText('lazy-open-4999')
 await source.press('End')
 await page.keyboard.insertText(' ')
 await expect(page.getByText('JSON 已修改，先更新预览。',{exact:true})).toBeVisible()
 await source.press('Control+z')
 await page.getByRole('button',{name:'更新静态预览'}).click()
 await expect(canvas).toBeVisible()
 await expect.poll(async()=>(await stats()).pretty).toBeGreaterThan(0)
 expect((await stats()).compact).toBe(0)
 // Viewing and undoing a raw change must not save or advance CAS.
 expect((await api(path)).version).toBe(screen.version+1)
})
