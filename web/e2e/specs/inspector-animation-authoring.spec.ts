import { expect, test, type Page } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

function bindingDialog(page:Page){return page.getByRole('dialog',{name:'数据绑定',exact:true})}
async function pickPoint(page:Page,device:string,name:string,openGroup=true){
 await bindingDialog(page).getByRole('button',{name:'测点选择',exact:true}).click()
 const picker=page.getByRole('dialog',{name:'点位选择',exact:true})
 if(openGroup){
  await picker.getByText('默认分组',{exact:true}).click()
  await picker.getByText(device,{exact:true}).click()
 }
 await picker.getByText(name,{exact:true}).first().click()
 await picker.getByRole('button',{name:'确定',exact:true}).click()
}
async function applyBinding(page:Page){
 await bindingDialog(page).getByRole('button',{name:'确定',exact:true}).click()
 await page.getByRole('button',{name:'保存草稿',exact:true}).click()
}

test('从动画折叠组绑定透明度，发布态按仿真点值应用规则', async ({ page }) => {
  const runtime = loadRuntime()
  const base = runtime.baseURL
  const api = async (path: string, method = 'GET', body?: unknown) => {
    const response = await fetch(base + '/api/v1' + path, {
      method,
      headers: { Cookie: `session=${runtime.session}`, Origin: base,
        ...(body === undefined ? {} : { 'Content-Type': 'application/json', 'X-CSRF-Token': runtime.csrf }) },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    const payload = await response.json()
    expect(response.ok, `${method} ${path}: ${response.status} ${JSON.stringify(payload)}`).toBeTruthy()
    return payload.data ?? payload
  }

  const slug = 'inspector-animation'
  const created = await api('/screens', 'POST', {name:'动画验收',slug,mode:'editable'})
  const endpoint = '/screens/' + created.id
  const connector = await api('/connections', 'POST', { name:'动画仿真',protocol:'simulator',options:{} })
  const sample = await api('/points', 'POST', {connectionId:connector.id,code:'ANIM.OPACITY',name:'不透明度模拟输入',type:'float64',scanMs:250,historyMode:'off',historyMs:1000,source:{kind:'constant',value:42}})
  await api(`/connections/${connector.id}/start`,'POST',{})
  await api(endpoint + '/draft', 'PUT', {
    expectedVersion:created.version,
    scene:{schemaVersion:1,mode:'editable',canvas:{width:240,height:140,background:'#ffffff',fit:'none',align:'top-left'},layers:[{id:'main'}],assets:[],objects:[{
      id:'animated-shape',type:'rect',layerId:'main',transform:[1,0,0,1,10,10],geometry:{width:100,height:80},style:{fill:'#ff0000'},bindings:[],actions:[],
    }]},
  })
  await page.context().addCookies([{name:'session',value:runtime.session,domain:'127.0.0.1',path:'/'}])
  page.on('dialog', dialog => dialog.accept())
  await page.goto(base + '/#' + endpoint + '/edit')
  const cv = page.locator('.editor-center canvas').first()
  await expect(cv).toBeVisible()
  const box = (await page.locator('.canvas-sizer').boundingBox())!
  await page.mouse.click(box.x + box.width * 40 / 240, box.y + box.height * 45 / 140)
  await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
  await page.getByRole('tab',{name:'动画',exact:true}).click()
  await expect(page.getByRole('button',{name:/流动/})).toHaveCount(0)
  await page.getByRole('button',{name:/透明度.*未绑定/}).click()
  await page.getByRole('button',{name:'到样式配置绑定',exact:true}).click()
  const panel=bindingDialog(page)
  await panel.getByLabel('透明度（0–1）',{exact:true}).fill('0.5')
  await pickPoint(page,'动画仿真','不透明度模拟输入')
  await applyBinding(page)
  const persisted = {property:'opacity',op:'mapRange',pointIds:[sample.id],params:{ranges:[{min:0,max:100,opacity:0.5}],defaultOpacity:0.6,unknownOpacity:0.3}}
  await expect.poll(async () => (await api(endpoint + '/draft')).scene.objects[0].bindings).toEqual([persisted])
  await api(endpoint + '/publish','POST',{expectedVersion:(await api(endpoint)).version,confirmWarnings:true})
  await page.goto(base + '/view/' + slug)
  const runtimeCanvas = page.getByRole('img',{name:'组态画面'}).locator('canvas').first()
  await expect(runtimeCanvas).toBeVisible()
  await expect.poll(async () => runtimeCanvas.evaluate((el:HTMLCanvasElement) => Array.from(el.getContext('2d')!.getImageData(35,35,1,1).data))).toEqual([255,0,0,128])
})

test('位置偏移可在检查器配置，发布移动后可命中，坏质量回原位', async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(method==='GET'?{}:{'X-CSRF-Token':rt.csrf}),...(body===undefined?{}:{'Content-Type':'application/json'})},
   body:body===undefined?undefined:JSON.stringify(body)})
  const result=await r.json();expect(r.ok,JSON.stringify(result)).toBe(true);return result.data
 }
 const slug='position-'+Date.now().toString(36)
 const c=await api('/connections','POST',{name:slug,protocol:'simulator'})
 const point=await api('/points','POST',{connectionId:c.id,code:slug,name:'轴位移模拟点',type:'float64',historyMode:'off',scanMs:100,source:{kind:'constant',value:25}})
 const s=await api('/screens','POST',{name:'位置验证',slug,mode:'editable'})
 const root='/screens/'+s.id
 await api(root+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:260,height:170,background:'#ffffff',fit:'none'},
  layers:[{id:'main'}],assets:[],objects:[{id:'target',type:'rect',layerId:'main',transform:[1,0,0,1,25,20],geometry:{width:40,height:40},
   style:{fill:'#145c94'},bindings:[],actions:[]},
   // Pin the content frame to the drawing so pixel checks stay in drawing coordinates.
   {id:'background',type:'rect',z:-1,layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:260,height:170},style:{fill:'#ffffff'},bindings:[],actions:[]}]}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 page.on('dialog',dialog=>dialog.accept())
 await page.goto(rt.baseURL+'/#'+root+'/edit')
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 await page.locator('.object-row[data-object-id="target"]').click()
 await page.getByRole('tab',{name:'动画',exact:true}).click()
 await page.getByRole('button',{name:/位置偏移.*未绑定/}).click()
 await page.getByRole('button',{name:'到样式配置绑定',exact:true}).click()
 const panel=bindingDialog(page)
 await panel.getByLabel('X 偏移',{exact:true}).fill('100')
 await panel.getByLabel('Y 偏移',{exact:true}).fill('60')
 await pickPoint(page,slug,'轴位移模拟点')
 await applyBinding(page)
 await expect.poll(async()=>(await api(root+'/draft')).scene.objects[0].bindings).toEqual([
  {property:'position',op:'mapRange',pointIds:[point.id],params:{ranges:[{min:0,max:100,dx:100,dy:60}]}},
 ])
 const current=await api(root)
 await api(root+'/publish','POST',{expectedVersion:current.version,confirmWarnings:true})
 await api('/connections/'+c.id+'/start','POST')
 await page.goto(rt.baseURL+'/view/'+slug)
 const canvas=page.getByRole('img',{name:'组态画面'}).locator('canvas').first()
 await expect(canvas).toBeVisible()
 const ink=(x:number,y:number)=>canvas.evaluate((cv:HTMLCanvasElement,p)=>Array.from(cv.getContext('2d')!.getImageData(p.x,p.y,1,1).data),{x,y})
 await expect.poll(()=>ink(140,95)).toEqual([20,92,148,255])
 expect(await ink(40,35)).not.toEqual([20,92,148,255])
 const box=(await page.getByRole('img',{name:'组态画面'}).boundingBox())!
 await page.mouse.click(box.x+140*box.width/260,box.y+95*box.height/170)
 const detail=page.getByRole('dialog',{name:'测点详情'})
 await expect(detail).toContainText('轴位移模拟点')
 await detail.getByRole('button',{name:'关闭',exact:true}).click()
 await api('/connections/'+c.id+'/stop','POST')
 await expect.poll(()=>ink(40,35)).toEqual([20,92,148,255])
 expect(await ink(140,95)).not.toEqual([20,92,148,255])
 expect((await api(root+'/draft')).scene.objects[0].transform).toEqual([1,0,0,1,25,20])
})

test('检查器表单配置阈值颜色，预览与模拟器运行相符，停采降级', async ({ page }) => {
 const rt=loadRuntime()
 const api=async (path:string,method='GET',body?:unknown)=>{
  const response=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(body!==undefined?{'Content-Type':'application/json','X-CSRF-Token':rt.csrf}:{})},
   body:body!==undefined?JSON.stringify(body):undefined})
  const payload=await response.json()
  expect(response.ok,method+' '+path+': '+JSON.stringify(payload)).toBe(true)
  return payload.data??payload
 }
 const run=Date.now().toString(36)
 const slug='inspector-colors-'+run
 const screen=await api('/screens','POST',{name:'阈值检查器回归',slug,mode:'editable'})
 const endpoint='/screens/'+screen.id
 const conn=await api('/connections','POST',{name:'阈值只读测试源',protocol:'simulator',options:{}})
 const point=await api('/points','POST',{connectionId:conn.id,code:'LEVEL.'+run,name:'液位模拟值',unit:'m',type:'float64',scanMs:250,
  historyMode:'off',historyMs:1000,source:{kind:'constant',value:100}})
 await api('/points','POST',{connectionId:conn.id,code:'RUN.'+run,name:'泵状态模拟值',type:'bool',scanMs:250,
  historyMode:'off',historyMs:1000,source:{kind:'bool',value:true}})
 await api('/connections/'+conn.id+'/start','POST',{})
 await api(endpoint+'/draft','PUT',{expectedVersion:screen.version,scene:{schemaVersion:1,mode:'editable',
  canvas:{width:240,height:140,background:'#ffffff',fit:'none',align:'top-left'},layers:[{id:'main'}],assets:[],
  objects:[{id:'vessel',type:'rect',layerId:'main',transform:[1,0,0,1,10,10],geometry:{width:100,height:80},
   style:{fill:'#263238'},bindings:[],actions:[]}]}})
 await page.context().addCookies([{ name:'session',value:rt.session,domain:'127.0.0.1',path:'/' }])
 page.on('dialog',dialog=>dialog.accept())
 await page.goto(rt.baseURL+'/#'+endpoint+'/edit')
 await page.locator('.object-row[data-object-id="vessel"]').click()
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 await page.getByRole('button',{name:'绑定填充颜色',exact:true}).click()
 const form=bindingDialog(page)
 const colors=form.getByRole('group',{name:'阈值颜色',exact:true})
 await expect(colors).toBeVisible()
 const save=form.getByRole('button',{name:'确定',exact:true})
 await pickPoint(page,'阈值只读测试源','泵状态模拟值')
 await expect(save).toBeDisabled()
 await expect(colors).toContainText('此绑定需要数值测点')
 await pickPoint(page,'阈值只读测试源','液位模拟值',false)
 await expect(form).toContainText('测点类型 float64 · m')
 await colors.getByRole('button',{name:'添加区间',exact:true}).click()
 await colors.getByLabel('区间 2 上限',{exact:true}).fill('200')
 await colors.getByLabel('区间 2 下限',{exact:true}).fill('99')
 await expect(save).toBeDisabled()
 await expect(colors).toContainText('颜色区间不能重叠')
 await colors.getByLabel('区间 2 下限',{exact:true}).fill('100')
 await colors.getByText('模拟预览',{exact:true}).click()
 await colors.getByLabel('模拟数值',{exact:true}).fill('100')
 const preview=colors.getByLabel('模拟颜色',{exact:true})
 await expect(preview).toHaveText('#b42318')
 await colors.getByLabel('模拟质量',{exact:true}).selectOption('stale')
 await expect(preview).toHaveText('#626e78')
 expect((await api(endpoint+'/draft')).scene.objects[0].bindings).toEqual([])
 await applyBinding(page)
 const rule={property:'fill',op:'rangeColor',pointIds:[point.id],params:{
  ranges:[{min:0,max:100,color:'#008060'},{min:100,max:200,color:'#b42318'}],defaultColor:'#dbe5ea',unknownColor:'#626e78',
 }}
 await expect.poll(async()=>(await api(endpoint+'/draft')).scene.objects[0].bindings).toEqual([rule])
 await api(endpoint+'/publish','POST',{expectedVersion:(await api(endpoint)).version,confirmWarnings:true})
 await page.goto(rt.baseURL+'/view/'+slug)
 const canvas=page.getByRole('img',{name:'组态画面'}).locator('canvas').first()
 const ink=()=>canvas.evaluate((cv:HTMLCanvasElement)=>Array.from(cv.getContext('2d')!.getImageData(35,35,1,1).data))
 await expect.poll(ink).toEqual([180,35,24,255])
 await api('/connections/'+conn.id+'/stop','POST',{})
 await expect.poll(ink,{timeout:12000}).toEqual([98,110,120,255])
})
