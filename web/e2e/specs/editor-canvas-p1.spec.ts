import { readToolRoute, toolChanges } from '../helpers/editorToolPixels'
import { expect, test, type Locator, type Page } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('选区等间距以两端为锚，撤销重做及保存重开保持坐标',async({page})=>{
  const rt=loadRuntime()
  const api=async(path:string,method='GET',body?:unknown)=>{
    const res=await fetch(rt.baseURL+'/api/v1'+path,{
      method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},
      body:body===undefined?undefined:JSON.stringify(body),
    })
    const json=await res.json()
    expect(res.ok,JSON.stringify(json)).toBe(true)
    return json.data
  }
  const created=await api('/screens','POST',{name:'等间距验收',slug:'spacing-'+Date.now(),mode:'editable'})
  const route='/screens/'+created.id
  const rect=(id:string,x:number,y:number,width:number,height:number)=>({
    id,type:'rect',layerId:'main',transform:[1,0,0,1,x,y],geometry:{width,height},style:{fill:'#265589'},bindings:[],actions:[],
  })
  await api(route+'/draft','PUT',{expectedVersion:created.version,scene:{
    schemaVersion:1,mode:'editable',canvas:{width:640,height:480},layers:[{id:'main'}],assets:[],
    objects:[rect('space-l',10,10,10,10),rect('space-m',28,28,20,20),rect('space-r',110,110,10,10),rect('untouched',180,90,12,14)],
  }})
  await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
  const url=rt.baseURL+'/#'+route+'/edit'
  await page.goto(url)
  const autosave=page.getByRole('checkbox',{name:'自动保存草稿'})
  if(await autosave.count())await autosave.uncheck()
  const row=(id:string)=>page.locator('.object-row[data-object-id="'+id+'"]')
  const button=(name:string)=>page.getByRole('button',{name,exact:true})
  await row('space-l').click()
  await row('space-m').click({modifiers:['Control']})
  await row('space-r').click({modifiers:['Control']})
  await expect(page.locator('.object-row.active')).toHaveCount(3)
  const surface=page.locator('.editor-center canvas').first()
  const initialCanvas=await surface.elementHandle()
  expect(initialCanvas).not.toBeNull()
  const untouchedBefore=(await api(route+'/draft')).scene.objects[3]
  for(const axis of ['水平等间距','垂直等间距']){
    await page.locator('summary').filter({hasText:/^对齐$/}).click()
    await button(axis).click()
    expect(await surface.evaluate((canvas,initial)=>canvas===initial,initialCanvas)).toBe(true)
  }
  await row('space-m').click()
  const field=(key:string)=>page.locator('[data-editor-key="space-m:'+key+'"]')
  await expect(field('x')).toHaveValue('55')
  await expect(field('y')).toHaveValue('55')
  await button('撤销').click()
  await row('space-m').click()
  await expect(field('x')).toHaveValue('55')
  await expect(field('y')).toHaveValue('28')
  await button('重做').click()
  await button('保存草稿').click()
  await expect.poll(async()=> (await api(route+'/draft')).scene.objects[1].transform.slice(4)).toEqual([55,55])
  const saved=await api(route+'/draft')
  expect(saved.scene.objects[0].transform.slice(4)).toEqual([10,10])
  expect(saved.scene.objects[2].transform.slice(4)).toEqual([110,110])
  expect(saved.scene.objects[3]).toEqual(untouchedBefore)
  await page.reload()
  await row('space-m').click()
  await expect(field('x')).toHaveValue('55')
  await expect(field('y')).toHaveValue('55')
})

test('5000 图元编辑、文字换行、多选、显隐和结构更新保留绘制表面', async ({ page }) => {
  const rt = loadRuntime()
  const api = async (path: string, method = 'GET', body?: unknown) => {
    const res = await fetch(rt.baseURL + '/api/v1' + path, { method, headers: { Cookie: 'session=' + rt.session, Origin: rt.baseURL,
      ...(body === undefined ? {} : { 'Content-Type': 'application/json', 'X-CSRF-Token': rt.csrf }) }, body: body === undefined ? undefined : JSON.stringify(body) })
    const json = await res.json(); expect(res.ok, JSON.stringify(json)).toBe(true); return json.data
  }
  test.setTimeout(120_000)
  const errors:string[]=[]
  page.on('pageerror',error=>errors.push(error.message))
  const screen=await api('/screens','POST',{name:'车间总览 · '+test.info().project.name,slug:'bench-'+Date.now(),mode:'editable'})
  const path='/screens/'+screen.id
  const label=(id:string,x:number)=>({id,type:'text',layerId:'main',z:1,transform:[1,0,0,1,x,36],
    geometry:{width:135,height:112,text:'循环水泵运行状态'},style:{fill:'#123456',fontSize:16},bindings:[],actions:[]})
  const tiles=Array.from({length:4998},(_,i)=>({
    id:'valve-'+i,type:'rect',layerId:'main',z:i+10,transform:[1,0,0,1,10+i%100*6,170+Math.floor(i/100)*5],
    geometry:{width:4,height:3},style:{fill:i%3?'#347fa0':'#0c5365'},bindings:[],actions:[],
  }))
  const scene={schemaVersion:1,mode:'editable',canvas:{width:620,height:440,background:'#ffffff'},
    layers:[{id:'main'}],assets:[],objects:[label('pump-a',60),label('pump-b',265),...tiles]}
  await api(path+'/draft','PUT',{expectedVersion:screen.version,scene})
  const originalObjects=(await api(path+'/draft')).scene.objects
  await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
  const opened=Date.now()
  await page.goto(rt.baseURL+'/#'+path+'/edit')
  await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
  const surface=page.locator('.editor-center .canvas canvas').first()
  await expect(surface).toBeVisible()
  const original=await surface.elementHandle()
  const ink=()=>surface.evaluate((el:HTMLCanvasElement)=>{
    const b=el.getBoundingClientRect(),page=el.closest('.canvas-sizer')!.getBoundingClientRect()
    const ox=(page.x-b.x)*el.width/b.width,oy=(page.y-b.y)*el.height/b.height
    const x=page.width/620*el.width/b.width,y=page.height/440*el.height/b.height
    const data=el.getContext('2d')!.getImageData(Math.round(ox+x*62),Math.round(oy+y*40),Math.round(x*120),Math.round(y*85)).data
    return data.reduce((n,v,i)=>n+(i%4===3&&v>0&&data[i-3]<130?1:0),0)
  })
  const lowerLineInk=()=>surface.evaluate((el:HTMLCanvasElement)=>{
    const b=el.getBoundingClientRect(),page=el.closest('.canvas-sizer')!.getBoundingClientRect()
    const ox=(page.x-b.x)*el.width/b.width,oy=(page.y-b.y)*el.height/b.height
    const x=page.width/620*el.width/b.width,y=page.height/440*el.height/b.height
    const data=el.getContext('2d')!.getImageData(Math.round(ox+x*64),Math.round(oy+y*74),Math.round(x*115),Math.round(y*32)).data
    let ink=0
    // Count the label's #123456 fill, not the nearby blue selection guides.
    for(let i=0;i<data.length;i+=4){
      if(data[i+3]>120&&Math.abs(data[i]-18)<=2&&Math.abs(data[i+1]-52)<=2&&Math.abs(data[i+2]-86)<=2)ink++
    }
    return ink
  })
  await expect.poll(ink).toBeGreaterThan(40)
  const initialMs=Date.now()-opened
  expect(await page.locator('.object-row').count()).toBeLessThan(100)
  const row=(id:string)=>page.locator('.object-row[data-object-id="'+id+'"]')
  const field=(name:string)=>page.locator('[data-editor-key="'+name+'"]')
  const button=(name:string)=>page.getByRole('button',{name,exact:true})
  const edit=async(name:string,value:string)=>{
    await field(name).fill(value)
    await field(name).blur()
    await expect(field(name)).toHaveValue(value)
  }
  await row('pump-a').click()
  const before=await ink()
  // Sample a persistent group of static pixels on every animation frame during
  // a font edit. A DOM-identity assertion alone cannot catch a blank redraw.
  await surface.evaluate((node:HTMLCanvasElement)=>{
    const monitor=(window as any).monitor={frames:0,blank:0,running:true}
    function inspect(){
      const pixels=node.getContext('2d')!.getImageData(0,Math.floor(node.height*.5),node.width,12).data
      if(!pixels.some((v,i)=>i%4===3&&v>0&&pixels[i-3]<100))monitor.blank++
      monitor.frames++
      if(monitor.running)requestAnimationFrame(inspect)
    }
    inspect()
  })
  // Count real editor calls in the browser, not just a helper microbenchmark.
  // The ordinary editor should not serialize all 5,000 objects at all.
  await page.evaluate(()=>{
    const original=JSON.stringify
    const counts={compact:0,pretty:0}
    JSON.stringify=function(value,...rest){
      if(Array.isArray(value?.objects)&&value.objects.length===5000){
        if(rest[1])counts.pretty++
        else counts.compact++
      }
      return Reflect.apply(original,JSON,[value,...rest])
    } as typeof JSON.stringify
    ;(window as any).finishSceneSerializationProbe=()=>{JSON.stringify=original;return counts}
  })
  let serialization
  try{await edit('pump-a:fontSize','27')}
  finally{serialization=await page.evaluate(()=>(window as any).finishSceneSerializationProbe())}
  expect(serialization).toEqual({compact:0,pretty:0})
  await expect.poll(ink).toBeGreaterThan(before)
  // Larger CJK text must visibly soft-wrap, not merely save a wrapping flag.
  await expect.poll(lowerLineInk).toBeGreaterThan(40)
  const wrappedInk=await lowerLineInk()
  await field('pump-a:textWrap').selectOption('none')
  await expect.poll(lowerLineInk).toBeLessThan(wrappedInk*.3)
  const unwrappedInk=await lowerLineInk()
  await button('多行编辑').click()
  await edit('pump-a:text','循环水泵\n运行状态')
  // Manual breaks still paint a second line when soft wrapping is off.
  await expect.poll(lowerLineInk).toBeGreaterThan(unwrappedInk+40)
  await edit('pump-a:fontFamily','serif')
  const monitor=await page.evaluate(()=>{const m=(window as any).monitor;m.running=false;return m})
  expect(monitor.frames).toBeGreaterThan(1)
  expect(monitor.blank).toBe(0)
  await row('pump-b').click({modifiers:['Control']})
  await expect(page.locator('.object-row.active')).toHaveCount(2)
  await edit('batch:fontSize','22')
  await field('batch:textWrap').selectOption('none')
  await page.getByRole('tab',{name:'图层',exact:true}).click()
  await expect(page.locator('.layer-objects .object-row.active')).toHaveCount(2)
  await expect(page.locator('.layer-head.linked')).toHaveCount(1)
  await button('保存草稿').click()
  await expect.poll(async()=> (await api(path+'/draft')).scene.objects[1].style.fontSize).toBe(22)
  const saved=(await api(path+'/draft')).scene.objects
  expect(saved[0].style.fontFamily).toBe('serif')
  expect(saved[0].geometry.text).toBe('循环水泵\n运行状态')
  for(const object of saved.slice(0,2))expect(object.style).toMatchObject({fontSize:22,textWrap:'none'})
  expect(saved.slice(2)).toEqual(originalObjects.slice(2))
  await button('撤销').click()
  await button('撤销').click()
  await row('pump-b').click()
  await expect(field('pump-b:fontSize')).toHaveValue('16')
  await row('pump-a').click()
  await expect(field('pump-a:fontSize')).toHaveValue('27')
  await button('重做').click()
  await button('重做').click()
  await row('pump-b').click()
  await expect(field('pump-b:fontSize')).toHaveValue('22')
  await button('撤销').click()
  await button('撤销').click()
  const search=page.getByRole('searchbox',{name:'查找图元'})
  await search.fill('valve-4997')
  await row('valve-4997').click()
  await search.clear()
  await page.getByRole('tab',{name:'列表',exact:true}).click()
  await expect(row('valve-4997')).toHaveClass(/active/)
  const timed=(control:Locator)=>control.evaluate(async (el:HTMLElement)=>{
    const start=performance.now()
    el.click()
    await new Promise<void>(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve())))
    return Math.round(performance.now()-start)
  })
  const rounds=[]
  for(let i=0;i<3;i++){
    await button('矩形').click()
    const start=await page.evaluate(()=>performance.now())
    await page.locator('.placement-overlay').click()
    const create=await page.evaluate(start=>new Promise<number>(resolve=>requestAnimationFrame(()=>requestAnimationFrame(()=>resolve(Math.round(performance.now()-start))))),start)
    await expect(page.locator('.editor-status')).toContainText('图元 5001')
    const hide=await timed(button('隐藏图元'))
    const show=await timed(button('显示图元'))
    const remove=await timed(button('删除图元'))
    await expect(page.locator('.editor-status')).toContainText('图元 5000')
    rounds.push({create,hide,show,remove})
    expect(await surface.evaluate((el,original)=>el===original,original)).toBe(true)
  }
  await button('放大').click()
  await expect.poll(()=>surface.evaluate((el:HTMLCanvasElement)=>Math.abs(el.width-el.clientWidth*devicePixelRatio))).toBeLessThanOrEqual(1)
  expect(await surface.evaluate((el,original)=>el===original,original)).toBe(true)
  const box=await page.locator('.canvas-sizer').boundingBox()
  await page.mouse.click(box!.x+82*box!.width/620,box!.y+54*box!.height/440)
  await expect(field('pump-a:fontSize')).toHaveValue('27')
  await expect(row('pump-a')).toHaveClass(/active/)
  await page.getByRole('tab',{name:'组件',exact:true}).click()
  await expect(page.locator('.catalog-tile').first()).toBeVisible()
  expect(errors).toEqual([])
  console.log('[editor-p1-metrics]',JSON.stringify({initialMs,rounds,monitor}))
  await page.screenshot({path:test.info().outputPath('editor.png')})
})

test('自动保存延迟写草稿，高级 JSON 按需生成，冲突不会覆盖远端', async ({ page }) => {
  const rt = loadRuntime()
  const api = async (path: string, method = 'GET', body?: unknown) => {
    const res = await fetch(rt.baseURL + '/api/v1' + path, {
      method, headers:{ Cookie:'session='+rt.session, Origin:rt.baseURL,
        ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf}) },
      body:body===undefined?undefined:JSON.stringify(body),
    })
    const json=await res.json()
    expect(res.ok,JSON.stringify(json)).toBe(true)
    return json.data
  }
  const screen=await api('/screens','POST',{name:'自动保存验收',slug:'autosave-'+Date.now(),mode:'editable'})
  const path='/screens/'+screen.id
  const scene={
    schemaVersion:1,mode:'editable',canvas:{width:620,height:440},layers:[{id:'main'}],assets:[],
    objects:[{id:'autosave-label',type:'text',layerId:'main',z:0,transform:[1,0,0,1,60,36],
      geometry:{width:140,height:45,text:'点位状态'},style:{fill:'#123456',fontSize:16},bindings:[],actions:[]}],
  }
  await api(path+'/draft','PUT',{expectedVersion:screen.version,scene})
  await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
  await page.goto(rt.baseURL+'/#'+path+'/edit')
  const button=(name:string)=>page.getByRole('button',{name,exact:true})
  const field=page.locator('[data-editor-key="autosave-label:fontSize"]')
  const row=page.locator('.object-row[data-object-id="autosave-label"]')
  const toolbar=page.locator('.scada-editor-bar')
  const saveSetting=page.getByRole('checkbox',{name:'自动保存草稿'})
  const raw=page.getByRole('textbox',{name:'Scene JSON'})
  let puts=0
  page.on('request',r=>{if(r.method()==='PUT'&&r.url().endsWith('/api/v1'+path+'/draft'))puts++})
  await expect(saveSetting).toBeChecked()
  await expect(button('发布检查')).toBeEnabled()
  await expect(raw).toHaveCount(0)
  await row.click()
  await page.evaluate(()=>{
    const nodes=document.querySelectorAll('.editor-tools,.section-toggle,.preset-card')
    const changes:MutationRecord[]=[]
    const observer=new MutationObserver(list=>changes.push(...list))
    nodes.forEach(node=>observer.observe(node,{attributes:true,attributeFilter:['disabled'],subtree:true}))
    ;(window as any).stopFontProbe=()=>{
      observer.disconnect()
      return changes.map(change=>(change.target as HTMLElement).title).sort()
    }
  })
  await field.focus()
  await field.press('ArrowUp')
  await expect(field).toHaveValue('17')
  await field.fill('25')
  await field.blur()
  // Only the clean-to-dirty transition changes commands. None should toggle off and on.
  expect(await page.evaluate(()=>(window as any).stopFontProbe())).toEqual(['撤销','重新加载草稿'].sort())
  await expect(button('发布检查')).toBeDisabled()
  await expect(toolbar.locator('.editor-state')).toHaveText('未保存')
  expect(puts).toBe(0)
  await button('高级 JSON').click()
  await expect(raw).toBeVisible()
  expect(JSON.parse(await raw.inputValue()).objects[0].style.fontSize).toBe(25)
  await raw.fill('{')
  await expect(page.getByText('JSON 已修改，先更新预览。',{exact:true})).toBeVisible()
  // Beyond the autosave deadline, raw/unapplied input is never written.
  await page.waitForTimeout(4200)
  expect(puts).toBe(0)
  await raw.fill(JSON.stringify({...scene,objects:[{...scene.objects[0],style:{...scene.objects[0].style,fontSize:25}}]}))
  await button('更新静态预览').click()
  await expect.poll(async()=> (await api(path+'/draft')).scene.objects[0].style.fontSize,{timeout:12_000}).toBe(25)
  await expect(toolbar.locator('.editor-state')).toHaveText('有草稿')
  expect(puts).toBe(1)
  expect((await api(path)).publishedVersionId || '').toBe('')

  await button('高级 JSON').click()
  await saveSetting.uncheck()
  await row.click()
  await field.fill('29');await field.blur()
  await expect(toolbar.locator('.editor-state')).toHaveText('未保存')
  await button('撤销').click()
  await expect(toolbar.locator('.editor-state')).toHaveText('有草稿')
  expect(puts).toBe(1)
  const remote=await api(path)
  await api(path+'/draft','PUT',{expectedVersion:remote.version,scene:{...scene,objects:[
    {...scene.objects[0],style:{...scene.objects[0].style,fontSize:31}},
  ]}})
  await saveSetting.check()
  await row.click()
  await field.fill('30');await field.blur()
  await expect(page.getByRole('alert').filter({hasText:'草稿版本已变化'})).toBeVisible({timeout:12_000})
  await expect(field).toHaveValue('30')
  await expect(toolbar.locator('.editor-state')).toHaveText('未保存 · 版本已变化')
  await expect(button('保存草稿')).toBeDisabled()
  expect((await api(path+'/draft')).scene.objects[0].style.fontSize).toBe(31)
  expect(puts).toBe(2)
})


test('画面设置打开时聚焦表单，背景不可聚焦，退出后回到原按钮', async ({ page }) => {
  const rt = loadRuntime()
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(rt.baseURL + '/#/screens/' + rt.screenId + '/edit')
  const trigger = page.locator('.doc-tab-settings')
  const dialog = page.getByRole('dialog', { name: '画面设置' })
  const width = dialog.getByRole('spinbutton', { name: '画布宽度' })
  const height = dialog.getByRole('spinbutton', { name: '画布高度' })

  await expect(trigger).toBeEnabled()
  await trigger.focus()
  await page.keyboard.press('Enter')
  await expect(dialog).toBeVisible()
  await expect(width).toBeFocused()
  await page.keyboard.press('Tab')
  await expect(height).toBeFocused()
  await page.keyboard.press('Shift+Tab')
  await expect(width).toBeFocused()
  // A focus call outside the native modal cannot move focus to the editor.
  await trigger.evaluate(el => (el as HTMLElement).focus())
  await expect(width).toBeFocused()

  const originalWidth = await width.inputValue()
  await width.fill(originalWidth === '321' ? '322' : '321')
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  await expect(trigger).toBeFocused()

  await page.keyboard.press('Enter')
  await expect(width).toHaveValue(originalWidth)
  await dialog.getByRole('button', { name: '取消' }).click()
  await expect(dialog).toBeHidden()
  await expect(trigger).toBeFocused()
})


test('画布两点绘制直角管线，预览和草稿一致，撤销重做为一步', async ({ page }) => {
  const rt = loadRuntime()
  const api = async (path: string, method = 'GET', body?: unknown) => {
    const response = await fetch(rt.baseURL + '/api/v1' + path, {
      method, headers: { Origin: rt.baseURL, Cookie: 'session=' + rt.session,
        ...(body === undefined ? {} : { 'Content-Type': 'application/json', 'X-CSRF-Token': rt.csrf }) },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    expect(response.ok, method + ' ' + path + ': ' + response.status).toBe(true)
    const payload = await response.json()
    return payload.data ?? payload
  }
  const created = await api('/screens', 'POST', { name: '直角管线测试', slug: 'pipe-'+Date.now().toString(36), mode: 'editable' })
  const root = '/screens/' + created.id
  await api(root + '/draft', 'PUT', { expectedVersion: created.version, scene: {
    schemaVersion: 1, mode: 'editable', canvas: { width: 640, height: 480 }, layers: [{ id: 'main' }], assets: [], objects: [],
  } })
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(rt.baseURL + '/#' + root + '/edit')
  const tool = page.getByRole('button', { name: '直角管线', exact: true })
  const overlay = page.locator('.pipe-tool-overlay')
  const pipe = page.locator('.object-row[data-object-id^="pipe-"]')

  await tool.click()
  await expect(overlay).toBeFocused()
  const first = async () => {
    const box = (await overlay.boundingBox())!
    const origin = await toolChanges(overlay, [[80,80]])
    await page.mouse.click(box.x + box.width / 8, box.y + box.height / 6)
    await origin([true])
    return box
  }
  await first()
  await page.keyboard.press('Escape')
  await expect(overlay).toHaveCount(0)
  await expect(tool).toBeFocused()
  await expect(pipe).toHaveCount(0)

  // Fit may have put this drawing at a non-unit scale. Client coordinates
  // target fractions of the current scaled sheet, not the viewport.
  await page.getByRole('button', { name: '放大', exact: true }).click()
  await tool.click()
  const box = await first()
  const endX = box.x + box.width * 3 / 8, endY = box.y + box.height / 3
  const ink = await toolChanges(overlay, [[150,80,6],[80,125,6]])
  await page.mouse.move(endX, endY)
  const readPath = () => readToolRoute(overlay)
  await ink([true,false])
  let path = await readPath()
  expect(path[1]).toEqual([path[2][0],path[0][1]])
  for (const [actual, expected] of [[path[0][0],80], [path[0][1],80], [path[2][0],240], [path[2][1],160]]) {
    expect(Math.abs(actual - expected)).toBeLessThan(2)
  }
  await page.keyboard.down('Shift')
  await expect.poll(async () => (await readPath())[1]).toEqual([path[0][0],path[2][1]])
  await ink([false,true])
  path = await readPath()
  await page.mouse.click(endX, endY)
  await page.keyboard.up('Shift')
  await expect(overlay).toHaveCount(0)
  await expect(pipe).toHaveCount(1)
  await expect(pipe).toHaveAttribute('aria-pressed', 'true')

  await page.getByRole('button', { name: '撤销', exact: true }).click()
  await expect(pipe).toHaveCount(0)
  await page.getByRole('button', { name: '重做', exact: true }).click()
  await expect(pipe).toHaveCount(1)
  await page.getByRole('button', { name: '保存草稿', exact: true }).click()
  await expect.poll(async () => (await api(root + '/draft')).scene.objects.length).toBe(1)
  const saved = (await api(root + '/draft')).scene.objects[0]
  expect(saved.type).toBe('polyline')
  expect(saved.bindings).toEqual([])
  expect(saved.actions).toEqual([])
  const absolute = saved.geometry.points.map(({x,y}: {x:number;y:number}) => [
    Math.round((x+saved.transform[4])*1000)/1000, Math.round((y+saved.transform[5])*1000)/1000,
  ])
  expect(absolute).toEqual(path)
})

test('多段直角管线逐段预览，退回拐点后一次保存与撤销', async ({ page }) => {
 const rt=loadRuntime()
 const api=async (path:string, data?:unknown, method=data===undefined?'GET':'POST')=>{
   const res=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
     ...(data===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:data===undefined?undefined:JSON.stringify(data)})
   expect(res.ok,path+': '+res.status).toBe(true)
   return (await res.json()).data
 }
 const {id,version}=await api('/screens',{name:'多段管线回归',slug:'pipe-waypoints-'+Date.now().toString(36),mode:'editable'})
 await api('/screens/'+id+'/draft',{expectedVersion:version,scene:{schemaVersion:1,mode:'editable',canvas:{width:640,height:480},layers:[{id:'main'}],assets:[],objects:[]}},'PUT')
 await page.context().addCookies([{ name:'session',value:rt.session,domain:'127.0.0.1',path:'/' }])
 await page.goto(rt.baseURL+'/#/screens/'+id+'/edit')
 await page.getByRole('button',{name:'直角管线',exact:true}).click()
 const overlay=page.locator('.pipe-tool-overlay')
 const box=(await overlay.boundingBox())!
 const click=async (x:number,y:number, bend=false)=>{
  if(bend) await page.keyboard.down('Shift')
  await page.mouse.click(box.x+box.width*x,box.y+box.height*y)
  if(bend) await page.keyboard.up('Shift')
 }
 await click(.10,.12)
 await page.keyboard.down('Alt')
 await click(.22,.19,true)
 await click(.34,.25)
 await page.keyboard.up('Alt')
 await expect(overlay).toHaveAttribute('data-waypoints','3')
 await page.keyboard.press('Backspace')
 await expect(overlay).toHaveAttribute('data-waypoints','2')
 await expect(page.locator('.object-row[data-object-id^="pipe-"]')).toHaveCount(0)
 await page.keyboard.down('Alt')
 await click(.38,.13)
 await page.keyboard.up('Alt')
 await page.mouse.move(box.x+box.width+3,box.y+10)
 const shown=await readToolRoute(overlay)
 expect(shown).toHaveLength(5)
 expect(shown[1]).toEqual([shown[0][0],shown[2][1]])
 expect(shown[3]).toEqual([shown[4][0],shown[2][1]])
 await page.keyboard.press('Enter')
 await expect(overlay).toHaveCount(0)
 const pipe=page.locator('.object-row[data-object-id^="pipe-"]')
 await expect(pipe).toHaveCount(1)
 await page.getByRole('button',{name:'撤销',exact:true}).click()
 await expect(pipe).toHaveCount(0)
 await page.getByRole('button',{name:'重做',exact:true}).click()
 await expect(pipe).toHaveCount(1)
 await page.getByRole('button',{name:'保存草稿',exact:true}).click()
 await expect.poll(async()=> (await api('/screens/'+id+'/draft')).scene.objects.length).toBe(1)
 const object=(await api('/screens/'+id+'/draft')).scene.objects[0]
 expect(object.geometry.points.map(({x,y}:{x:number;y:number})=>[
   Math.round((x+object.transform[4])*1000)/1000,Math.round((y+object.transform[5])*1000)/1000,
 ])).toEqual(shown)
})

test('直角管线吸附设备端口，Ctrl 可临时绕过吸附', async ({ page }) => {
 const rt=loadRuntime()
 const api=async (path:string, method='GET', data?:unknown)=>{
   const res=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
     ...(data===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:data===undefined?undefined:JSON.stringify(data)})
   expect(res.ok,path+': '+res.status).toBe(true)
   return (await res.json()).data
 }
 const screen=await api('/screens','POST',{name:'设备端口管线',slug:'pipe-port-'+Date.now().toString(36),mode:'editable'})
 const root='/screens/'+screen.id
 await api(root+'/draft','PUT',{expectedVersion:screen.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:640,height:480},layers:[{id:'main'}],assets:[],
  objects:[{id:'tank',type:'rect',layerId:'main',transform:[1,0,0,1,240,160],geometry:{width:120,height:80},style:{stroke:'#1463be'},bindings:[],actions:[]}]} })
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+root+'/edit')
 await page.getByRole('button',{name:'放大',exact:true}).click()
 await page.getByRole('button',{name:'直角管线',exact:true}).click()
 const overlay=page.locator('.pipe-tool-overlay')
 const box=(await overlay.boundingBox())!
 await page.mouse.click(box.x+box.width*60/640,box.y+box.height*140/480)
 const hoverX=box.x+box.width*240/640-4, hoverY=box.y+box.height*200/480+3
 const indicator=await toolChanges(overlay,[[240,194,1]])
 await page.keyboard.down('Control')
 await page.mouse.move(hoverX,hoverY)
 await expect(overlay).not.toHaveAttribute('data-port',/.+/)
 await page.keyboard.up('Control')
 await page.mouse.move(hoverX+1,hoverY)
 await expect(overlay).toHaveAttribute('data-port','240,200')
 await indicator([true])
 await page.mouse.click(hoverX+1,hoverY)
 await expect(overlay).toHaveCount(0)
 await page.getByRole('button',{name:'保存草稿',exact:true}).click()
 await expect.poll(async()=>(await api(root+'/draft')).scene.objects.length).toBe(2)
 const draft=(await api(root+'/draft')).scene
 const route=draft.objects.find((object:{type:string})=>object.type==='polyline')
 const end=route.geometry.points.at(-1)
 expect([end.x+route.transform[4],end.y+route.transform[5]].map(n=>Math.round(n*1000)/1000)).toEqual([240,200])
 expect(draft.objects.find((object:{id:string})=>object.id==='tank').transform).toEqual([1,0,0,1,240,160])
})

for(const pipeTool of ['直角管线','节点管道'] as const)test(pipeTool+'随设备移动，同步撤销、保存重开、删除解绑和发布', async ({ page }) => {
 const rt=loadRuntime()
 const api=async (path:string, method='GET', data?:unknown)=>{
   const res=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
     ...(data===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:data===undefined?undefined:JSON.stringify(data)})
   const json=await res.json()
   expect(res.ok,path+': '+JSON.stringify(json)).toBe(true)
   return json.data
 }
 const slug='pipe-topology-'+Date.now().toString(36)
 const screen=await api('/screens','POST',{name:'持久设备连接回归'+pipeTool,slug,mode:'editable'})
 const root='/screens/'+screen.id
 const shape=(id:string,x:number,y:number)=>({id,type:'rect',layerId:'main',transform:[1,0,0,1,x,y],geometry:{width:80,height:60},style:{fill:'#1e5a72'},bindings:[],actions:[]})
 await api(root+'/draft','PUT',{expectedVersion:screen.version,scene:{schemaVersion:1,mode:'editable',
   canvas:{width:640,height:480,background:'#fff'},layers:[{id:'main'}],assets:[],objects:[shape('tank-a',90,105),shape('tank-b',295,175)]}})
 await page.context().addCookies([{ name:'session',value:rt.session,domain:'127.0.0.1',path:'/' }])
 await page.goto(rt.baseURL+'/#'+root+'/edit')
 const button=(name:string)=>page.getByRole('button',{name,exact:true})
 const surface=page.locator('.editor-center .canvas canvas').first()
 const original=await surface.elementHandle()
 await button(pipeTool).click()
 const overlay=page.locator('.pipe-tool-overlay')
 let box=(await overlay.boundingBox())!
 const at=(x:number,y:number)=>[box.x+box.width*x/640,box.y+box.height*y/480] as const
 if(pipeTool==='直角管线'){
  await page.mouse.click(...at(170,135))
  await page.mouse.click(...at(295,205))
 }else{
  await page.mouse.move(...at(170,135))
  await page.mouse.down()
  await page.mouse.move(...at(295,205),{steps:8})
  await page.mouse.up()
 }
 await expect(overlay).toHaveCount(0)
 const save=async ()=>{
  const version=(await api(root)).version
  await button('保存草稿').click()
  await expect.poll(async()=>(await api(root)).version).toBeGreaterThan(version)
  return (await api(root+'/draft')).scene.objects
 }
 const route=(objects:any[])=>objects.find(o=>o.type==='polyline')
 const endpoints=(p:any)=>[p.geometry.points[0],p.geometry.points.at(-1)].map(({x,y})=>[x+p.transform[4],y+p.transform[5]])
 let path=route(await save())
 expect(path.pipeTopology).toMatchObject({version:1,start:{objectId:'tank-a',side:'right'},end:{objectId:'tank-b',side:'left'}})
 expect(endpoints(path)).toEqual([[170,135],[295,205]])

 box=(await page.locator('.canvas-sizer').boundingBox())!
 await page.mouse.move(...at(125,130))
 await page.mouse.down()
 await page.mouse.move(...at(158,151),{steps:6})
 await page.mouse.up()
 expect(await surface.evaluate((el,startingSurface)=>el===startingSurface,original)).toBe(true)
 const moved=await save()
 path=route(moved)
 const [x,y]=moved.find((o:any)=>o.id==='tank-a').transform.slice(4)
 expect(x).toBeGreaterThan(110)
 expect(y).toBeGreaterThan(115)
 expect(endpoints(path)[0][0]).toBeCloseTo(x+80,3)
 expect(endpoints(path)[0][1]).toBeCloseTo(y+30,3)
 expect(endpoints(path)[1]).toEqual([295,205])

 await button('撤销').click()
 const restored=await save()
 expect(restored.find((o:any)=>o.id==='tank-a').transform.slice(4)).toEqual([90,105])
 expect(endpoints(route(restored))).toEqual([[170,135],[295,205]])
 await button('重做').click()
 expect(endpoints(route(await save()))).toEqual(endpoints(path))
 await page.reload()

 const tankB=page.locator('.object-row[data-object-id="tank-b"]')
 await tankB.click()
 const width=page.locator('[data-editor-key="tank-b:height"]')
 await width.fill('100')
 await width.blur()
 path=route(await save())
 expect(endpoints(path)[1]).toEqual([295,225])
 expect(path.pipeTopology.end.objectId).toBe('tank-b')

 const autosave=page.getByRole('checkbox',{name:'自动保存草稿'})
 await autosave.uncheck()
 await page.evaluate(()=>{
  const stringify=JSON.stringify
  let sceneWrites=0
  JSON.stringify=function(value,...args){
   if(value?.schemaVersion===1&&Array.isArray(value?.objects))sceneWrites++
   return Reflect.apply(stringify,JSON,[value,...args])
  } as typeof JSON.stringify
  ;(window as any).endPipeRemovalProbe=()=>{JSON.stringify=stringify;return sceneWrites}
 })
 try{
  await button('删除图元').click()
  await expect(tankB).toHaveCount(0)
 }finally{
  expect(await page.evaluate(()=>(window as any).endPipeRemovalProbe())).toBe(0)
 }
 const detached=await save()
 expect(detached.some((o:any)=>o.id==='tank-b')).toBe(false)
 expect(route(detached).pipeTopology.end).toBeUndefined()
 expect(endpoints(route(detached))[1]).toEqual([295,225])
 await button('撤销').click()
 const reattached=await save()
 expect(reattached.map((o:any)=>o.id)).toEqual(['tank-a','tank-b',path.id])
 expect(route(reattached).pipeTopology.end.objectId).toBe('tank-b')

 const version=(await api(root)).version
 await api(root+'/publish','POST',{expectedVersion:version,confirmWarnings:true})
 const runtimeRoute=route((await api('/runtime/'+slug+'/scene')).objects)
 expect(runtimeRoute.pipeTopology).toBeUndefined()
 if(pipeTool==='节点管道'){
  expect(path.pipeTopology.routing).toBe('direct')
  expect(runtimeRoute.style.pipeBand).toBe(true)
  expect(runtimeRoute.geometry.points).toHaveLength(2)
 }
 expect(endpoints(runtimeRoute)).toEqual(endpoints(path))
 await page.goto(rt.baseURL+'/view/'+slug)
 await expect(page.locator('canvas').first()).toBeVisible()
})

// Two separate editors share a login, but neither may silently absorb or
// overwrite the other tab's draft. Only ports used by the isolated E2E app.
test('两个标签页并发编辑：中断重试、失去回执与切图都不覆盖草稿', async ({ page }) => {
  const rt = loadRuntime()
  const api = async (path: string, method = 'GET', body?: unknown) => {
    const res = await fetch(rt.baseURL + '/api/v1' + path, {
      method, headers: { Cookie: 'session=' + rt.session, Origin: rt.baseURL,
        ...(body === undefined ? {} : { 'Content-Type': 'application/json', 'X-CSRF-Token': rt.csrf }) },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    const result = await res.json()
    expect(res.ok, JSON.stringify(result)).toBe(true)
    return result.data
  }
  const screen = await api('/screens', 'POST', {
    name: '双标签草稿验收', slug: 'two-drafts-' + Date.now(), mode: 'editable',
  })
  const path = '/screens/' + screen.id
  const draft = path + '/draft'
  await api(draft, 'PUT', { expectedVersion: screen.version, scene: {
    schemaVersion: 1, mode: 'editable', canvas: { width: 620, height: 440 }, layers: [{ id: 'main' }], assets: [],
    objects: [{ id: 'draft-label', type: 'text', layerId: 'main', z: 0, transform: [1, 0, 0, 1, 60, 36],
      geometry: { width: 140, height: 45, text: '双标签' },
      style: { fill: '#123456', fontSize: 16 }, bindings: [], actions: [] }],
  } })
  const baseline = (await api(path)).version
  const url = rt.baseURL + '/#' + path + '/edit'
  const endpoint = rt.baseURL + '/api/v1' + draft
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  const other = await page.context().newPage()
  const field = (tab: Page) => tab.locator('[data-editor-key="draft-label:fontSize"]')
  const state = (tab: Page) => tab.locator('.scada-editor-bar .editor-state')
  const save = (tab: Page) => tab.getByRole('button', { name: '保存草稿', exact: true })
  const conflict = (tab: Page) => tab.getByRole('alert').filter({ hasText: '草稿版本已变化' })
  const edit = async (tab: Page, size: number) => {
    await field(tab).fill(String(size))
    await field(tab).blur()
    await expect(state(tab)).toHaveText('未保存')
  }
  const persisted = async (size: number, delta: number) => {
    const row = await api(path)
    expect(row.version).toBe(baseline + delta)
    expect(row.publishedVersionId || '').toBe('')
    expect((await api(draft)).scene.objects[0].style.fontSize).toBe(size)
  }
  const submitted: number[][] = [[], []]
  try {
    for (const [index, tab] of [page, other].entries()) {
      tab.on('request', r => {
        if (r.method() === 'PUT' && r.url() === endpoint) submitted[index].push(r.postDataJSON().expectedVersion)
      })
      await tab.goto(url)
      await tab.getByRole('checkbox', { name: '自动保存草稿' }).uncheck()
      await tab.locator('.object-row[data-object-id="draft-label"]').click()
      await expect(field(tab)).toHaveValue('16')
    }
    await edit(page, 21)
    await edit(other, 25)
    // No request reached the backend. Retry must use the same saved version.
    await page.route(endpoint, route => route.abort('failed'), { times: 1 })
    const failed = page.waitForEvent('requestfailed', r => r.method() === 'PUT' && r.url() === endpoint)
    await save(page).click()
    await failed
    await expect(save(page)).toBeEnabled()
    await expect(state(page)).toHaveText('未保存')
    await expect(field(page)).toHaveValue('21')
    await persisted(16, 0)
    await save(page).click()
    await expect(state(page)).toHaveText('有草稿')
    await persisted(21, 1)

    // The second tab holds a real stale snapshot. Dismissing navigation
    // must leave its unsaved edit available, including the lazy JSON view.
    const stale = other.waitForResponse(r => r.url() === endpoint && r.request().method() === 'PUT')
    await save(other).click()
    expect((await stale).status()).toBe(409)
    await expect(conflict(other)).toBeVisible()
    await expect(save(other)).toBeDisabled()
    const dialog = other.waitForEvent('dialog').then(async d => {
      const prompt = d.message()
      await d.dismiss()
      return prompt
    })
    await other.evaluate(() => { location.hash = '/screens' })
    expect(await dialog).toContain('未保存')
    await expect(other).toHaveURL(url)
    await expect(field(other)).toHaveValue('25')
    await other.getByRole('button', { name: '高级 JSON', exact: true }).click()
    const raw = other.getByRole('textbox', { name: 'Scene JSON' })
    await expect(raw).toBeVisible()
    expect(JSON.parse(await raw.inputValue()).objects[0].style.fontSize).toBe(25)
    await persisted(21, 1)

    // This time the server committed but the response was lost. Never
    // optimistically advance expectedVersion or duplicate a successful save.
    await edit(page, 29)
    let committed = false
    await page.route(endpoint, async route => {
      const response = await route.fetch({ maxRetries: 0 })
      committed = response.ok()
      await response.dispose()
      await route.abort('failed')
    }, { times: 1 })
    const lost = page.waitForEvent('requestfailed', r => r.method() === 'PUT' && r.url() === endpoint)
    await save(page).click()
    await lost
    expect(committed).toBe(true)
    await expect(save(page)).toBeEnabled()
    await expect(state(page)).toHaveText('未保存')
    await persisted(29, 2)
    await save(page).click()
    await expect(conflict(page)).toBeVisible()
    await expect(save(page)).toBeDisabled()
    await expect(field(page)).toHaveValue('29')
    await persisted(29, 2)
    expect(submitted).toEqual([[baseline, baseline, baseline + 1, baseline + 1], [baseline]])
  } finally {
    await other.close()
  }
})
