import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('单次拖动只产生一条命令；两次位移可独立撤销与重做且不重建画布', async ({ page }) => {
  test.setTimeout(90_000)
  const runtime = loadRuntime()
  async function api(path: string, method = 'GET', body?: unknown) {
    const result = await fetch(runtime.baseURL + '/api/v1' + path, {
      method, headers: { Cookie: 'session=' + runtime.session, Origin: runtime.baseURL,
        ...(body === undefined ? {} : { 'Content-Type': 'application/json', 'X-CSRF-Token': runtime.csrf }) },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    const json = await result.json()
    expect(result.ok, method + ' ' + path + ': ' + JSON.stringify(json).slice(0, 200)).toBeTruthy()
    return json.data
  }
  const created = await api('/screens', 'POST', { name: '拖拽重绘验收', slug: 'drag-repaint-regression', mode: 'editable' })
  const endpoint = '/screens/' + created.id
  const rect = (id: string, x: number, y: number, width: number, height: number, fill: string, z: number) => ({
    id, z, type: 'rect', layerId: 'main', transform: [1, 0, 0, 1, x, y],
    geometry: { width, height }, style: { fill }, actions: [], bindings: [],
  })
  const objects = Array.from({ length: 1000 }, (_, i) => rect('static-' + i, 8+(i%50)*12, 200+Math.floor(i/50)*12, 7, 7, '#c9d4e8', i))
  objects.push(rect('movable', 125, 95, 90, 50, '#3264c9', 1000))
  await api(endpoint + '/draft', 'PUT', {
    expectedVersion: created.version,
    scene: { schemaVersion: 1, mode: 'editable', canvas: { width: 620, height: 465, background: '#eeeeee' },
      layers: [{ id: 'main' }], assets: [], objects },
  })
  await page.context().addCookies([{ name: 'session', value: runtime.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(runtime.baseURL + '/#' + endpoint + '/edit')
  const surface = page.locator('.editor-center canvas').first()
  await expect(surface).toBeVisible()
  const onScreen = async (sceneX: number, sceneY: number) => {
    const box = await page.locator('.canvas-sizer').boundingBox()
    if (!box) throw new Error('未找到编辑器画布')
    return { x: box.x + sceneX * box.width / 620, y: box.y + sceneY * box.height / 465 }
  }
  await page.getByRole('checkbox', {name:'自动保存草稿'}).uncheck()
  const undo = page.getByRole('button', { name: '撤销', exact: true })
  const redo = page.getByRole('button', { name: '重做', exact: true })
  await expect(undo).toBeDisabled()
  // Stay away from the pivot handle at the selected object's center.
  for (const [sceneX, delta, expectedX] of [[150, 42, 167], [192, 38, 205]]) {
    const from = await onScreen(sceneX, 113), to = await onScreen(sceneX + delta, 113)
    await page.mouse.move(from.x, from.y)
    await page.mouse.down()
    await page.mouse.move(to.x, to.y, { steps: 24 })
    if (expectedX === 167) await expect(undo).toBeDisabled()
    // Compare the surface at the actual drop (not before the initial layout fit)
    // to the painted surface two browser frames later.
    await page.evaluate(() => {
      (window as any).__dragCanvasRetained = new Promise<boolean>(resolve => {
        window.addEventListener('pointerup', () => {
          const before = document.querySelector('.editor-center canvas')
          requestAnimationFrame(() => requestAnimationFrame(() =>
            resolve(before !== null && before === document.querySelector('.editor-center canvas')),
          ))
        }, { once: true, capture: true })
      })
    })
    await page.mouse.up()
    expect(await page.evaluate(() => (window as any).__dragCanvasRetained), '平移后的图形应继续使用同一画布').toBe(true)
    await expect(page.locator('input[data-editor-key="movable:x"]')).toHaveValue(String(expectedX))
  }
  const saveX = async (expected: number) => {
    await page.getByRole('button', { name: '保存草稿', exact: true }).click()
    await expect.poll(async () => {
      const reply = await api(endpoint + '/draft')
      return reply.scene.objects.find((o: any) => o.id === 'movable')?.transform[4]
    }).toBeCloseTo(expected, 0)
  }
  await undo.click()
  await saveX(167)
  await undo.click()
  await saveX(125)
  await expect(undo).toBeDisabled()
  await redo.click()
  await saveX(167)
  await redo.click()
  await saveX(205)
  await expect(redo).toBeDisabled()
})

test('多选组合与普通图元整体移动，含锁定对象时不发生部分位移', async ({ page }) => {
  const runtime=loadRuntime(), base=runtime.baseURL
  async function api(path:string,method='GET',body?:unknown){
    const response=await fetch(base+'/api/v1'+path,{method,headers:{Cookie:'session='+runtime.session,Origin:base,...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':runtime.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
    const json=await response.json();expect(response.ok,JSON.stringify(json)).toBeTruthy();return json.data
  }
  const created=await api('/screens','POST',{name:'组合多选测试',slug:'group-multidrag-test',mode:'editable'}), endpoint='/screens/'+created.id
  const rect=(id:string,x:number,y:number,parentId?:string,locked=false)=>({id,type:'rect',layerId:'main',parentId,locked,transform:[1,0,0,1,x,y],geometry:{width:40,height:30},style:{fill:'#4477bb'},actions:[],bindings:[]})
  const group={id:'group-one',type:'group',layerId:'main',transform:[1,0,0,1,0,0],geometry:{width:0,height:0},style:{},actions:[],bindings:[],compat:{source:{a:{'mgp.type':33}}}}
  const objects=[group,rect('child-one',50,50,'group-one'),rect('child-two',95,50,'group-one'),rect('standalone',180,50),rect('locked',300,50,undefined,true)]
  await api(endpoint+'/draft','PUT',{expectedVersion:created.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:500,height:300},layers:[{id:'main'}],assets:[],objects}})
  await page.context().addCookies([{name:'session',value:runtime.session,domain:'127.0.0.1',path:'/'}])
  await page.goto(base+'/#'+endpoint+'/edit')
  const canvas=page.locator('.editor-center canvas').first();await expect(canvas).toBeVisible()
  async function pt(x:number,y:number){const box=await page.locator('.canvas-sizer').boundingBox();if(!box)throw Error('画布不可见');return {x:box.x+x*box.width/500,y:box.y+y*box.height/300}}
  // A successful polling GET from the test runner does not imply that
  // the editor finished its own version readback and re-enabled input.
  const save=async()=>{
    const button=page.getByRole('button',{name:'保存草稿',exact:true})
    const response=page.waitForResponse(r=>r.request().method()==='PUT'&&r.url()===base+'/api/v1'+endpoint+'/draft')
    await button.click()
    expect((await response).ok()).toBe(true)
    await expect(button).toBeEnabled()
    await expect(page.locator('.scada-editor-bar .editor-state')).toHaveText('有草稿')
  }
  await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
  let first=await pt(60,60),other=await pt(190,60),end=await pt(80,75)
  await page.mouse.click(first.x,first.y)
  await page.keyboard.down('Shift');await page.mouse.click(other.x,other.y);await page.keyboard.up('Shift')
  await expect(page.getByText('已选择 2 个图元',{exact:false})).toBeVisible()
  await page.mouse.move(first.x,first.y);await page.mouse.down();await page.mouse.move(end.x,end.y,{steps:6})
  await canvas.dispatchEvent('pointercancel',{pointerId:1,pointerType:'mouse',bubbles:true})
  await page.mouse.up()
  await expect(page.getByRole('button',{name:'撤销',exact:true})).toBeDisabled()
  await save()
  const cancelled=(await api(endpoint+'/draft')).scene.objects
  for(const [id,x] of [['child-one',50],['child-two',95],['standalone',180]] as const)expect(cancelled.find((o:any)=>o.id===id).transform[4]).toBe(x)
  first=await pt(60,60);other=await pt(190,60);end=await pt(80,75)
  await page.mouse.move(first.x,first.y);await page.mouse.down();await page.mouse.move(end.x,end.y,{steps:6});await page.mouse.up()
  await save()
  await expect.poll(async()=>(await api(endpoint+'/draft')).scene.objects.find((o:any)=>o.id==='standalone').transform[4]).toBeCloseTo(200,0)
  const moved=(await api(endpoint+'/draft')).scene.objects
  for(const [id,x] of [['child-one',70],['child-two',115],['standalone',200]] as const)expect(moved.find((o:any)=>o.id===id).transform[4]).toBeCloseTo(x,0)
  await page.getByRole('button',{name:'撤销',exact:true}).click()
  await save()
  await expect.poll(async()=>(await api(endpoint+'/draft')).scene.objects.find((o:any)=>o.id==='standalone').transform[4]).toBe(180)
  const firstAgain=await pt(60,60),locked=await pt(310,60),endAgain=await pt(80,75)
  await page.mouse.click(firstAgain.x,firstAgain.y)
  await page.keyboard.down('Shift');await page.mouse.click(locked.x,locked.y);await page.keyboard.up('Shift')
  await expect(page.getByText('已选择 2 个图元', {exact:false})).toBeVisible()
  const blockedDrag=page.getByText('选中对象包含无法安全移动的图元，未执行拖动')
  await expect(blockedDrag).toHaveCount(0)
  await page.mouse.move(firstAgain.x,firstAgain.y);await page.mouse.down()
  await page.mouse.move(firstAgain.x+1,firstAgain.y+1)
  await expect(blockedDrag).toHaveCount(0)
  await page.mouse.move(endAgain.x,endAgain.y,{steps:6});await page.mouse.up()
  await expect(page.getByText('选中对象包含无法安全移动的图元，未执行拖动')).toBeVisible()
  await save()
  const unchanged=(await api(endpoint+'/draft')).scene.objects
  for(const [id,x] of [['child-one',50],['child-two',95],['locked',300]] as const)expect(unchanged.find((o:any)=>o.id===id).transform[4]).toBe(x)
  await page.keyboard.press('Delete')
  await expect(page.getByText('选中对象包含无法安全删除的图元，未执行删除')).toBeVisible()
  await save()
  expect((await api(endpoint+'/draft')).scene.objects).toHaveLength(objects.length)
  await page.getByRole('tab',{name:'列表',exact:true}).click()
  const groupRow=page.locator('button.object-row[data-object-id="group-one"]')
  await expect(groupRow).toHaveAccessibleName(/组合/)
  await groupRow.click()
  await page.getByRole('button',{name:'删除组合',exact:true}).click()
  await save()
  const deleted=(await api(endpoint+'/draft')).scene.objects
  expect(deleted.map((o:any)=>o.id)).toEqual(['standalone','locked'])
  await page.getByRole('button',{name:'撤销',exact:true}).click()
  await save()
  await expect.poll(async()=>(await api(endpoint+'/draft')).scene.objects.map((o:any)=>o.id)).toEqual(objects.map(o=>o.id))
})
