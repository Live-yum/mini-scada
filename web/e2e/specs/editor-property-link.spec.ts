import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('双击组合内图元后直接绑定数值、保留颜色、支持清除和撤销',async({page})=>{
 test.setTimeout(90_000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const data=await r.json();expect(r.ok,JSON.stringify(data).slice(0,200)).toBe(true);return data.data
 }

 const conn=await api('/connections','POST',{name:'5000点批量验证',protocol:'simulator',options:{}})
 const batch={count:5000,prefix:'模拟点',intervalMs:1000,kind:'increment',min:0,max:100,step:1}
 await api('/connections/'+conn.id+'/simulated-points','POST',batch)
 const points=await api('/points?connectionId='+conn.id+'&pageSize=100')
 expect(points.total).toBe(5000)
 await api('/connections/'+conn.id+'/start','POST',{})
 const pt=(await api('/points?q='+encodeURIComponent('模拟点4999'))).items[0]
 const slug='links-'+Date.now().toString(36)
 const screen=await api('/screens','POST',{name:'绑定测试',slug,mode:'editable'})
 const path='/screens/'+screen.id
 const base={layerId:'main',transform:[1,0,0,1,0,0],style:{},bindings:[],actions:[]}
 const color={property:'fill',op:'rangeColor',pointIds:[pt.id],params:{ranges:[{min:0,max:100,color:'#008060'}],defaultColor:'#dbe5ea',unknownColor:'#626e78'}}
 const readingId='b56d8f4a14d7458d9a10c986f1a3e63b'
 const objects=[
  {...base,id:'g',type:'group',geometry:{width:0,height:0},compat:{source:{a:{'mgp.type':33}}}},
  {...base,id:'box',type:'rect',parentId:'g',transform:[1,0,0,1,40,40],geometry:{width:280,height:130},style:{fill:'#212121'}},
  {...base,id:readingId,type:'text',parentId:'g',z:2,transform:[1,0,0,1,70,60],geometry:{width:160,height:45,text:'#.###'},style:{fill:'#00ff00',fontSize:24},bindings:[color]}]
 await api(path+'/draft','PUT',{expectedVersion:screen.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:450,height:300},layers:[{id:'main'}],assets:[],objects}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 await expect(page.locator('.editor-center canvas').first()).toBeVisible()
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 const box=(await page.locator('.canvas-sizer').boundingBox())!
 const at=(x:number,y:number)=>[box.x+x*box.width/450,box.y+y*box.height/300] as const
 const selectedRow=page.locator('.object-row[aria-pressed="true"]')
 await page.mouse.click(...at(255,140))
 await expect(selectedRow).toHaveAttribute('data-object-id','g')
 await page.mouse.dblclick(...at(255,140))
 await expect(selectedRow).toHaveAttribute('data-object-id','box')
 await page.mouse.dblclick(...at(91,78))
 await expect(selectedRow).toHaveAttribute('data-object-id',readingId)
 await expect(selectedRow).toHaveAccessibleName(/#\.###/)
 await expect(selectedRow).not.toContainText(readingId)
 await expect(selectedRow).not.toHaveAttribute('title',new RegExp(readingId))
 await expect(page.locator('.identity-detail')).toHaveCount(0)
 const button=(name:string)=>page.getByRole('button',{name,exact:true})
 await page.screenshot({path:test.info().outputPath('right.png')})
 await button('绑定文本内容').click()
 const modal=page.getByRole('dialog',{name:'数据绑定'})
 const displayRule=modal.getByRole('combobox',{name:'显示规则',exact:true})
 await expect(displayRule).toBeVisible()
 await expect(displayRule).toHaveValue('identity')
 await expect(modal.locator('summary').filter({hasText:'显示规则'})).toHaveCount(0)
 await page.screenshot({path:test.info().outputPath('empty.png')})
 await modal.getByRole('button',{name:'测点选择'}).click()
 const picker=page.getByRole('dialog',{name:'点位选择'})
 await picker.getByText('默认分组',{exact:true}).click()
 await picker.getByText('5000点批量验证',{exact:true}).click()
 await expect(picker.locator('.rows').last().locator('button').first()).toBeVisible()
 await page.screenshot({path:test.info().outputPath('picker.png')})
 await picker.getByPlaceholder('搜索点位名称或标识').fill('模拟点4999')
 await page.route('**/api/v1/values/latest', route=>route.abort(),{times:1})
 await picker.getByText('模拟点4999',{exact:true}).first().click()
 const info=picker.getByRole('region',{name:'点位信息'})
 await expect(info).toContainText('连接 5000点批量验证')
 await expect(info).toContainText('类型 '+pt.type)
 await expect(info).toContainText('单位 '+(pt.unit||'未设置'))
 await expect(info).toContainText('质量读取失败')
 await expect(picker.getByRole('button',{name:'确定'})).toBeEnabled()
 const latest=page.waitForRequest(r=>r.url().endsWith('/values/latest'))
 await info.getByRole('button',{name:'刷新质量'}).click()
 expect((await latest).postDataJSON().pointIds).toEqual([pt.id])
 await expect(info.locator('.quality-badge')).toHaveAttribute('data-quality','good')
 await expect(info.locator('time')).toBeVisible()
 await page.screenshot({path:test.info().outputPath('binding-context.png')})
 await picker.getByRole('button',{name:'确定'}).click()
 const code=modal.locator('.cm-content')
 await code.click()
 await code.press('Control+a')
 await page.keyboard.insertText('return window')
 await expect(modal.getByRole('alert')).toContainText('不支持')
 await expect(modal.getByRole('button',{name:'确定'})).toBeDisabled()
 await code.press('Control+a')
 await page.keyboard.insertText('return value + 1000')
 await displayRule.selectOption('formatNumber')
 await expect(modal.getByLabel('小数位数')).toBeVisible()
 await modal.getByLabel('小数位数').fill('3')
 await expect(modal.locator('.text-preview strong')).toHaveText(/^1\d{3}\.\d{3}$/,{timeout:15000})
 await page.screenshot({path:test.info().outputPath('dialog.png')})
 await modal.getByRole('button',{name:'确定'}).click()
 await expect(button('绑定文本内容')).toHaveAttribute('aria-pressed','true')
 await button('保存草稿').click()
 const read=async()=> (await api(path+'/draft')).scene.objects[2].bindings
 await expect.poll(read).toEqual([color,{property:'text',op:'formatNumber',params:{decimals:3,suffix:''},pointIds:[pt.id],transformScript:'return value + 1000'}])
 await button('绑定文本内容').click()
 await expect(modal.getByRole('button',{name:'测点选择'})).toContainText('模拟点4999')
 await expect(code).toContainText('return value + 1000')
 await modal.getByRole('button',{name:'测点选择'}).click()
 await expect(picker.getByText('5000点批量验证',{exact:true}).locator('..')).toHaveAttribute('aria-pressed','true')
 await picker.getByRole('button',{name:'取消'}).click()
 await expect(code).toContainText('return value + 1000')
 await modal.getByRole('button',{name:'清除'}).click()
 await expect(button('绑定文本内容')).toHaveAttribute('aria-pressed','false')
 await button('撤销').click()
 await expect(button('绑定文本内容')).toHaveAttribute('aria-pressed','true')
 await api(path+'/publish','POST',{expectedVersion:(await api(path)).version,confirmWarnings:true})
 await page.goto(rt.baseURL+'/view/'+slug)
 await expect(page.locator('canvas').first()).toBeVisible()
 await page.waitForTimeout(1500)
 await page.screenshot({path:test.info().outputPath('viewer.png')})
})
