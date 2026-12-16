import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('无指定字体的画布可加载随服务提供的中文后备字体', async ({ page }) => {
  const rt = loadRuntime()
  const full = '/fonts/noto-sans-sc.ttf'
  const requests:string[]=[]
  page.on('request',request=>{if(request.resourceType()==='font')requests.push(request.url())})
  const compact = page.waitForResponse(r=>r.url().includes('mini-scada-cjk') && r.url().endsWith('.woff2'))
  await page.goto(rt.viewURL)
  const response=await compact
  expect(response.status()).toBe(200)
  expect((await response.body()).length).toBeLessThan(2*1024*1024)
  const result = await page.evaluate(async () => {
    const faces = await document.fonts.load('32px "Mini SCADA CJK"', '中文')
    const canvas = document.createElement('canvas')
    canvas.width = 64; canvas.height = 48
    const ctx = canvas.getContext('2d')!
    const glyph = (text: string) => {
      ctx.clearRect(0, 0, canvas.width, canvas.height)
      ctx.font = '32px "Mini SCADA CJK"'; ctx.fillStyle = '#000'; ctx.fillText(text, 0, 35)
      return canvas.toDataURL()
    }
    return { loaded: faces.length > 0 && faces.every(face => face.status === 'loaded'), distinct: glyph('中') !== glyph('文') }
  })
  expect(result).toEqual({ loaded: true, distinct: true })
  expect(requests.filter(url=>url.endsWith(full))).toHaveLength(0)
  const fallback=page.waitForResponse(r=>r.url().endsWith(full))
  const rare=await page.evaluate(async()=>{
    const faces=await document.fonts.load('32px "Mini SCADA CJK"', '龘')
    return faces.some(face=>face.status==='loaded')
  })
  expect((await fallback).status()).toBe(200)
  expect(rare).toBe(true)
})

test('画面设置弹窗拒绝无效尺寸，合法尺寸和适配可撤销', async ({ page }) => {
  const rt = loadRuntime()
  const api = async (path: string, method = 'GET', body?: unknown) => {
    const response = await fetch(rt.baseURL + '/api/v1' + path, { method, headers: { Origin: rt.baseURL, Cookie: 'session=' + rt.session,
      ...(body === undefined ? {} : { 'X-CSRF-Token': rt.csrf, 'Content-Type': 'application/json' }) }, body: body === undefined ? undefined : JSON.stringify(body) })
    const json = await response.json(); expect(response.ok, JSON.stringify(json)).toBe(true); return json.data
  }
  const created = await api('/screens', 'POST', { name: '画布属性验收', slug: 'inline-canvas-properties', mode: 'editable' })
  const path = '/screens/' + created.id
  await api(path + '/draft', 'PUT', { expectedVersion: created.version, scene: { schemaVersion: 1, mode: 'editable', canvas: { width: 320, height: 200, background: '#11223380' }, layers: [{ id: 'main' }], assets: [], objects: [] } })
  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(rt.baseURL + '/#' + path + '/edit')
  await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
  const inspector = page.getByRole('complementary', { name: '检查器' })
  await expect(inspector.getByLabel('画布宽度',{exact:true})).toHaveCount(0)
  const opener=page.getByRole('button',{name:'画面设置',exact:true})
  const modal=page.getByRole('dialog',{name:'画面设置',exact:true})
  const width=modal.getByRole('spinbutton',{name:'画布宽度',exact:true})
  const fit=modal.getByRole('combobox',{name:'画面适配',exact:true})
  const apply=modal.getByRole('button',{name:'应用',exact:true})
  let writes=0
  page.on('request',req=>{
    if(req.method()==='PUT'&&new URL(req.url()).pathname==='/api/v1'+path+'/draft')writes++
  })
  await opener.click()
  await expect(width).toHaveValue('320')
  await expect(width).toBeFocused()
  await expect(fit).toHaveValue('contain')
  await width.fill('0')
  await apply.click()
  await expect(modal).toBeVisible()
  expect(await width.evaluate((input:HTMLInputElement)=>input.validity.rangeUnderflow)).toBe(true)
  await width.fill('320.5')
  await apply.click()
  expect(await width.evaluate((input:HTMLInputElement)=>input.validity.stepMismatch)).toBe(true)
  await expect(modal).toBeVisible()
  // The application guard must also reject a programmatic submit that does not run native validity.
  await modal.locator('form').evaluate(form=>form.dispatchEvent(new Event('submit',{bubbles:true,cancelable:true})))
  await expect(modal.getByRole('alert')).toContainText('画布宽度需为 1–50000 的整数')
  expect(writes).toBe(0)
  expect((await api(path)).version).toBe(created.version + 1)
  await page.keyboard.press('Escape')
  await expect(opener).toBeFocused()
  await opener.click()
  await expect(width).toHaveValue('320')
  await width.fill('400')
  await fit.selectOption('width')
  await apply.click()
  await expect(modal).toHaveCount(0)
  await page.getByRole('button', { name: '撤销', exact: true }).click()
  await opener.click()
  await expect(width).toHaveValue('320')
  await expect(fit).toHaveValue('contain')
  await page.keyboard.press('Escape')
  await page.getByRole('button', { name: '重做', exact: true }).click()
  await opener.click()
  await expect(width).toHaveValue('400')
  await expect(fit).toHaveValue('width')
  await page.keyboard.press('Escape')
  expect(writes).toBe(0)
  await page.getByRole('button', { name: '保存草稿', exact: true }).click()
  await expect.poll(async () => (await api(path)).version).toBeGreaterThan(created.version + 1)
  const draft = await api(path + '/draft')
  expect(draft.scene.canvas).toMatchObject({ width: 400, height: 200, background: '#11223380', fit: 'width' })
})
