import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('检查器用区间表单配置颜色，重开后发布并随仿真质量切换', async ({page}) => {
  const runtime = loadRuntime()
  const base = runtime.baseURL
  const api = async (path: string, method = 'GET', body?: unknown) => {
    const response = await fetch(base + '/api/v1' + path, {
      method,
      headers: {Cookie:`session=${runtime.session}`,Origin:base,
        ...(body === undefined ? {} : {'Content-Type':'application/json','X-CSRF-Token':runtime.csrf})},
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    const payload = await response.json()
    expect(response.ok, `${method} ${path}: ${response.status} ${JSON.stringify(payload)}`).toBeTruthy()
    return payload.data ?? payload
  }
  const run = Date.now().toString(36)
  const slug = 'inspector-color-rules-' + run
  const screen = await api('/screens','POST',{name:'颜色阈值验收',slug,mode:'editable'})
  const endpoint = '/screens/' + screen.id
  const connector = await api('/connections','POST',{name:'颜色规则仿真',protocol:'simulator',options:{}})
  const point = await api('/points','POST',{connectionId:connector.id,code:'COLOR.ANIM.'+run,name:'颜色阈值输入',type:'float64',
    scanMs:250,historyMode:'off',historyMs:1000,source:{kind:'constant',value:42}})
  await api(`/connections/${connector.id}/start`,'POST',{})
  await api(endpoint + '/draft','PUT',{expectedVersion:screen.version,
    scene:{schemaVersion:1,mode:'editable',canvas:{width:240,height:140,background:'#ffffff',fit:'none',align:'top-left'},layers:[{id:'main'}],assets:[],objects:[{
      id:'rule-shape',type:'rect',layerId:'main',transform:[1,0,0,1,10,10],geometry:{width:100,height:80},
      style:{fill:'#ff0000'},bindings:[],actions:[],
    }]},
  })
  await page.context().addCookies([{name:'session',value:runtime.session,domain:'127.0.0.1',path:'/'}])
  page.on('dialog', dialog => dialog.accept())
  const edit = base + '/#' + endpoint + '/edit'
  const selectTarget = async () => {
    // The editable workspace can extend beyond the published artboard.
    // Select the actual object, not a pixel computed from the viewport size.
    await page.locator('.object-row[data-object-id="rule-shape"]').click()
  }
  await page.goto(edit)
  await selectTarget()
  await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
  const link=page.getByRole('button',{name:'绑定填充颜色',exact:true})
  await link.click()
  const panel=page.getByRole('dialog',{name:'数据绑定',exact:true})
  await expect(panel).toBeVisible()
  await page.keyboard.press('Escape')
  await expect(panel).toHaveCount(0)
  await expect(link).toBeFocused()
  await link.click()
  const displayRule=panel.getByRole('combobox',{name:'显示规则',exact:true})
  await expect(displayRule).toBeVisible()
  await expect(displayRule).toHaveValue('rangeColor')
  await displayRule.selectOption('enumColor')
  await expect(panel.getByRole('group',{name:'布尔颜色',exact:true})).toBeVisible()
  await displayRule.selectOption('rangeColor')
  const form = panel.getByRole('group',{name:'阈值颜色',exact:true})
  await expect(form).toBeVisible()
  await expect(panel.getByRole('textbox',{name:'规则参数（JSON）'})).toHaveCount(0)
  await form.getByRole('button',{name:'添加区间'}).click()
  await form.getByLabel('区间 2 下限',{exact:true}).fill('100')
  await form.getByLabel('区间 2 上限',{exact:true}).fill('120')
  await form.getByLabel('未知质量颜色',{exact:true}).fill('#ff00ff')
  await panel.getByRole('button',{name:'测点选择',exact:true}).click()
  const picker=page.getByRole('dialog',{name:'点位选择',exact:true})
  await picker.getByText('默认分组',{exact:true}).click()
  await picker.getByText('颜色规则仿真',{exact:true}).click()
  await picker.getByText('颜色阈值输入',{exact:true}).click()
  await picker.getByRole('button',{name:'确定',exact:true}).click()
  const persisted = {property:'fill',op:'rangeColor',pointIds:[point.id],
    params:{ranges:[{min:0,max:100,color:'#008060'},{min:100,max:120,color:'#b42318'}],defaultColor:'#dbe5ea',unknownColor:'#ff00ff'}}
  await panel.getByRole('button',{name:'确定',exact:true}).click()
  await page.getByRole('button',{name:'保存草稿',exact:true}).click()
  await expect.poll(async () => (await api(endpoint+'/draft')).scene.objects[0].bindings).toEqual([persisted])

  const saved = await api(endpoint+'/draft')
  await page.reload()
  await selectTarget()
  await page.getByRole('tab',{name:'绑定概览',exact:true}).click()
  const overview=page.getByRole('region',{name:'已保存绑定',exact:true})
  await expect(overview.getByText('rangeColor',{exact:true})).toBeVisible()
  await overview.getByRole('button',{name:/rangeColor/}).click()
  await expect(overview.locator('.binding-card')).toContainText('#ff00ff')
  await page.getByRole('button',{name:'发布草稿',exact:true}).click()
  expect(saved.versionId).toMatch(/^[0-9a-f]{32}$/)
  await expect.poll(async () => (await api(endpoint)).publishedVersionId).toBe(saved.versionId)

  await page.goto(base+'/view/'+slug)
  const canvas = page.getByRole('img',{name:'组态画面'}).locator('canvas').first()
  await expect(canvas).toBeVisible()
  const pixel = () => canvas.evaluate((el: HTMLCanvasElement)=>Array.from(el.getContext('2d')!.getImageData(35,35,1,1).data))
  await expect.poll(pixel).toEqual([0,128,96,255]) // Good: 42 is inside the first non-overlapping interval
  await api(`/connections/${connector.id}/stop`,'POST',{})
  await expect.poll(pixel).toEqual([255,0,255,255]) // live bad/missing data must never keep showing Good green
})

test('填充和描边共用一行，桌面和窄屏均可独立用键盘打开绑定', async ({page}) => {
  const rt=loadRuntime()
  await page.setViewportSize({width:1440,height:900})
  await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
  await page.goto(rt.baseURL+'/#/screens/'+rt.screenId+'/edit')
  await page.locator('.object-row[data-object-id="box"]').click()
  const inspector=page.getByRole('complementary',{name:'检查器'})
  const row=inspector.getByRole('group',{name:'图元颜色',exact:true})
  const fill=row.getByLabel('填充',{exact:true})
  const stroke=row.getByLabel('描边',{exact:true})
  const modal=page.getByRole('dialog',{name:'数据绑定',exact:true})
  async function checkRow(){
    await expect(fill).toBeVisible()
    await expect(stroke).toBeVisible()
    const a=(await fill.boundingBox())!,b=(await stroke.boundingBox())!
    const viewport=(await inspector.boundingBox())!
    expect(Math.abs(a.y-b.y)).toBeLessThanOrEqual(1)
    expect(a.x+a.width).toBeLessThan(b.x)
    expect(b.x+b.width).toBeLessThanOrEqual(viewport.x+viewport.width)
    for(const [color,linkName] of [[fill,'绑定填充颜色'],[stroke,'绑定描边颜色']] as const){
      const link=row.getByRole('button',{name:linkName,exact:true})
      await color.focus()
      await page.keyboard.press('Tab')
      await expect(link).toBeFocused()
      await page.keyboard.press('Enter')
      await expect(modal.getByRole('group',{name:'阈值颜色',exact:true})).toBeVisible()
      await page.keyboard.press('Escape')
      await expect(modal).toHaveCount(0)
      await expect(link).toBeFocused()
    }
  }
  await checkRow()
  await page.setViewportSize({width:390,height:800})
  await expect(page.locator('.scene-editor')).toHaveClass(/narrow-panels/)
  if(!await inspector.isVisible())await page.getByRole('button',{name:'切换检查器',exact:true}).click()
  await checkRow()
})
