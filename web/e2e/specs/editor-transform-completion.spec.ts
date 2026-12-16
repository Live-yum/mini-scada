import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('数据转换：Tab 补全和缩进、规则直选、重新打开及运行像素',async({page})=>{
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
 const bindingButton=page.getByRole('button',{name:'绑定文本内容',exact:true})
 await bindingButton.click()
 const modal=page.getByRole('dialog',{name:'数据绑定'})
 const code=modal.getByLabel('转换脚本')
 const rule=modal.getByRole('combobox',{name:'显示规则',exact:true})
 const save=modal.getByRole('button',{name:'确定',exact:true})
 const header=modal.locator('pre.signature').first()
 for(const line of [
  '@param {any} value - 测点值','@param {number} quality - 质量码',
  '@param {string} timestamp - 时间戳','@param {Object} data - 节点对象',
  'function (value, quality, timestamp, data) {',
 ])await expect(header).toContainText(line)
 await expect(modal.locator('pre.signature').last()).toHaveText('}')
 await expect(code).toHaveText('return value')
 await expect(modal.getByText('变量与示例',{exact:true})).toHaveCount(0)
 await expect(modal.locator('summary').filter({hasText:'显示规则'})).toHaveCount(0)
 await expect(rule).toBeVisible()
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
 await page.keyboard.press('Tab')
 await expect(code).toHaveText('return value')
 await expect(code).toBeFocused()
 await expect(modal.getByRole('listbox')).toHaveCount(0)
 const currentLine=code.locator('.cm-line').first()
 await page.keyboard.press('Tab')
 await expect.poll(()=>currentLine.textContent()).toBe('  return value')
 await expect(code).toBeFocused()
 await page.keyboard.press('Shift+Tab')
 await expect.poll(()=>currentLine.textContent()).toBe('return value')
 await expect(code).toBeFocused()

 await page.keyboard.press('Escape')
 await expect(modal).toBeVisible()
 await page.keyboard.press('Tab')
 await expect(rule).toBeFocused()
 await page.keyboard.press('Shift+Tab')
 await expect(code).toBeFocused()
 await page.keyboard.press('Escape')
 await page.keyboard.press('Shift+Tab')
 await expect(modal.getByRole('button',{name:'数据转换',exact:true})).toBeFocused()
 await expect.poll(()=>currentLine.textContent()).toBe('return value')

 await replace('return val')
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
 await rule.selectOption('formatNumber')
 await modal.getByLabel('小数位数').fill('3')
 await replace(script)
 await expect(modal.locator('.text-preview strong')).toHaveText(/^40[1-7]\.000$/)
 await expect(save).toBeEnabled()
 await save.click()
 await expect(modal).toHaveCount(0)
 await page.getByRole('button',{name:'保存草稿',exact:true}).click()
 await expect.poll(async()=> (await api(path+'/draft')).scene.objects[0].bindings[0]).toMatchObject({
  transformScript:script,op:'formatNumber',params:{decimals:3},pointIds:[pt.id],
 })
 await page.reload({waitUntil:'domcontentloaded'})
 await expect(page.locator('.editor-center canvas').first()).toBeVisible()
 await page.locator('[data-object-id=conversion-readout]').click()
 await bindingButton.click()
 await expect(code).toHaveText(script,{useInnerText:true})
 await expect(rule).toHaveValue('formatNumber')
 await expect(modal.getByLabel('小数位数')).toHaveValue('3')
 await expect(modal.locator('.text-preview strong')).toHaveText(/^40[1-7]\.000$/)
 await code.focus()
 await page.keyboard.press('Escape')
 await page.keyboard.press('Tab')
 await expect(rule).toBeFocused()
 await page.keyboard.press('Escape')
 await expect(modal).toHaveCount(0)
 await expect(bindingButton).toBeFocused()
 await api(path+'/publish','POST',{expectedVersion:(await api(path)).version,confirmWarnings:true})
 const {token}=await api(path+'/tokens','POST',{expiresInHours:1})

 // Observe the real native canvas draw, then sample its pixels in the only
 // expected text color. The synthetic drawing contains no other colored shapes.
 await page.addInitScript(()=>{
  const evidence={text:'',painted:false}
  Object.assign(window,{__convertedDrawn:evidence})
  const primitive=CanvasRenderingContext2D.prototype.fillText
  CanvasRenderingContext2D.prototype.fillText=function(text,x,y,maxWidth){
   if(maxWidth===undefined)primitive.call(this,text,x,y)
   else primitive.call(this,text,x,y,maxWidth)
   if(evidence.painted||!/^40[1-7]\.000$/.test(text))return
   evidence.text=text
   const pixels=this.getImageData(0,0,this.canvas.width,this.canvas.height).data
   for(let i=0;i<pixels.length;i+=4){
    if(pixels[i]===17&&pixels[i+1]===96&&pixels[i+2]===93&&pixels[i+3]>=220){
     evidence.painted=true
     break
    }
   }
  }
 })
 await page.goto(rt.baseURL+'/view/'+slug+'#token='+token,{waitUntil:'domcontentloaded'})
 await expect(page.locator('canvas').first()).toBeVisible()
 await expect.poll(()=>page.evaluate(()=>Reflect.get(window,'__convertedDrawn'))).toMatchObject({
  text:expect.stringMatching(/^40[1-7]\.000$/),painted:true,
 })
})
