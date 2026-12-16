import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('数据转换：键盘补全、实际测点试算、保存发布及只读画布',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const response=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const data=await response.json()
  expect(response.ok,JSON.stringify(data).slice(0,200)).toBe(true)
  return data.data
 }
 const name='转换合成连接',prefix='验证转换测点'
 const conn=await api('/connections','POST',{name,protocol:'simulator',options:{}})
 await api('/connections/'+conn.id+'/simulated-points','POST',{count:1,prefix,intervalMs:1000,kind:'increment',min:1,max:7,step:1})
 await api('/connections/'+conn.id+'/start','POST',{})
 const pt=(await api('/points?connectionId='+conn.id)).items[0]
 const slug='transform-check-'+Date.now().toString(36)
 const screen=await api('/screens','POST',{name:'转换合成验证',slug,mode:'editable'})
 const path='/screens/'+screen.id
 const scene={schemaVersion:1,mode:'editable',canvas:{width:500,height:300},
  layers:[{id:'main'}],assets:[],objects:[
   {id:'conversion-readout',name:'转换验证文本',type:'text',layerId:'main',transform:[1,0,0,1,30,30],
    geometry:{width:300,height:60,text:'等待转换'},style:{fill:'#11605d',fontSize:24},bindings:[],actions:[]},
  ]}
 await api(path+'/draft','PUT',{expectedVersion:screen.version,scene})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit',{waitUntil:'domcontentloaded'})
 await expect(page.locator('.editor-center canvas').first()).toBeVisible()
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 await page.locator('[data-object-id=conversion-readout]').click()
 await page.getByRole('button',{name:'绑定文本内容',exact:true}).click()
 const modal=page.getByRole('dialog',{name:'数据绑定'})
 const code=modal.getByLabel('转换脚本')
 const save=modal.getByRole('button',{name:'确定',exact:true})
 await modal.getByRole('button',{name:'测点选择'}).click()
 const picker=page.getByRole('dialog',{name:'点位选择'})
 await picker.getByText('默认分组',{exact:true}).click()
 await picker.getByText(name,{exact:true}).click()
 await picker.getByText(pt.name,{exact:true}).first().click()
 await picker.getByRole('button',{name:'确定',exact:true}).click()
 await expect(modal.locator('.text-preview strong')).toHaveText(/^[1-7]$/)

 async function replace(value:string){
  await code.click()
  await code.press('Control+a')
  await page.keyboard.insertText(value)
 }
 await replace('return val')
 const valueOption=modal.getByRole('option',{name:/value/})
 await expect(valueOption).toHaveAttribute('aria-selected','true')
 await page.keyboard.press('Enter')
 await expect(code).toHaveText('return value')
 await replace('return Math.')
 await expect(modal.getByRole('option',{name:/sqrt/})).toBeVisible()
 await code.press('Escape')
 await expect(modal.getByRole('listbox')).toHaveCount(0)
 await expect(modal).toBeVisible()

 await replace('return 1 / 0;')
 await expect(modal.getByRole('alert')).toContainText('当前测点无法执行此转换')
 await expect(save).toBeDisabled()
 await replace('return unknownInput;')
 await expect(modal.getByRole('alert')).toContainText('不支持此变量')
 await expect(code).toHaveAttribute('aria-invalid','true')
 await expect(save).toBeDisabled()

 const script='value = Number(value) + 400;\nreturn value;'
 await replace(script)
 await expect(modal.locator('.text-preview strong')).toHaveText(/^40[1-7]$/)
 await expect(save).toBeEnabled()
 await save.click()
 await expect(modal).toHaveCount(0)
 await page.getByRole('button',{name:'保存草稿',exact:true}).click()
 await expect.poll(async()=> (await api(path+'/draft')).scene.objects[0].bindings[0]?.transformScript).toBe(script)
 await api(path+'/publish','POST',{expectedVersion:(await api(path)).version,confirmWarnings:true})
 const {token}=await api(path+'/tokens','POST',{expiresInHours:1})

 // Record only the numeric text actually submitted to the viewer's Canvas2D.
 await page.addInitScript(()=>{
  const drawn:string[]=[]
  Object.assign(window,{__convertedDrawn:drawn})
  const primitive=CanvasRenderingContext2D.prototype.fillText
  CanvasRenderingContext2D.prototype.fillText=function(text,x,y,maxWidth){
   if(typeof text==='string'&&/^40[1-7]$/.test(text)&&drawn.length<20)drawn.push(text)
   return maxWidth===undefined?primitive.call(this,text,x,y):primitive.call(this,text,x,y,maxWidth)
  }
 })
 await page.goto(rt.baseURL+'/view/'+slug+'#token='+token,{waitUntil:'domcontentloaded'})
 await expect(page.locator('canvas').first()).toBeVisible()
 await expect.poll(()=>page.evaluate(()=>Reflect.get(window,'__convertedDrawn')?.length??0)).toBeGreaterThan(0)
})
