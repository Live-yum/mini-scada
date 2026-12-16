import { expect, test, type Page } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

const layoutKey = 'mini-scada.editor.layout.v1'
const desktopLayout = { left: 310, right: 375, bottom: 135, collapsedLeft: true, collapsedRight: false, collapsedBottom: false }

async function geometry(page: Page) {
  return page.evaluate(() => {
    const canvas = document.querySelector<HTMLElement>('.canvas-scroll')!.getBoundingClientRect()
    const viewport = document.documentElement.clientWidth
    return { width: canvas.width, height: canvas.height, overflow: document.documentElement.scrollWidth - viewport,
      offenders: Array.from(document.querySelectorAll<HTMLElement>('body *'))
        .filter(el => el.getBoundingClientRect().right > viewport + 1 && !!el.offsetWidth)
        .slice(0, 20).map(el => String(el.className)) }
  })
}

async function drawingPixels(page: Page) {
  return page.locator('.canvas-sizer canvas').evaluate((el: HTMLCanvasElement) => {
    const context = el.getContext('2d')!
    const view = el.getBoundingClientRect()
    const drawing = el.closest('.canvas-sizer')!.getBoundingClientRect()
    // Known blue rectangle and separate white background, in document coordinates.
    return [[.40,.45],[.73,.73]].map(([x,y]) => [...context.getImageData(
      Math.floor((drawing.x + drawing.width*x! - view.x) * el.width/view.width),
      Math.floor((drawing.y + drawing.height*y! - view.y) * el.height/view.height), 1, 1).data])
  })
}

test('窄屏先显示完整工作区，左右栏不挤压、键盘可开关，保留桌面布局及工程像素', async ({ page }) => {
  const rt = loadRuntime()
  await page.setViewportSize({ width:390, height:844 })
  await page.context().addCookies([{ name:'session', value:rt.session, domain:'127.0.0.1', path:'/' }])
  await page.addInitScript(({ key, state }) => {
    if (localStorage.getItem(key) === null) localStorage.setItem(key, JSON.stringify(state))
  }, { key:layoutKey, state:desktopLayout })
  await page.goto(rt.baseURL + '/#/screens/' + rt.screenId + '/edit')
  const canvas = page.locator('.canvas-scroll')
  await expect(canvas.locator('canvas')).toBeVisible()
  const toolbar = page.getByRole('toolbar', { name:'组态编辑工具条' })
  const left = page.locator('#editor-panel-left'), right = page.locator('#editor-panel-right')
  const leftToggle = toolbar.getByRole('button', { name:'切换资源面板' })
  const rightToggle = toolbar.getByRole('button', { name:'切换检查器' })
  const before = await geometry(page)
  console.log('390px editor start', JSON.stringify(before))
  expect(before.width).toBeGreaterThan(350)
  expect(before.height).toBeGreaterThan(350)
  expect(before.overflow).toBe(0)
  await expect(left).toBeHidden()
  await expect(right).toBeHidden()
  await expect.poll(() => drawingPixels(page)).toEqual([[47,111,237,255], [255,255,255,255]])
  await page.screenshot({ path:test.info().outputPath('editor-390-canvas.png') })

  await leftToggle.focus()
  await leftToggle.press('Enter')
  await expect(left).toBeVisible()
  await expect(leftToggle).toHaveAttribute('aria-pressed','true')
  expect(await geometry(page)).toMatchObject({ width:before.width, height:before.height, overflow:0 })
  await left.getByRole('tab', { name:'组件', exact:true }).press('Escape')
  await expect(left).toBeHidden()
  await expect(leftToggle).toBeFocused()

  await leftToggle.press('Space')
  await rightToggle.press('Space')
  await expect(left).toBeHidden()
  await expect(right).toBeVisible()
  await expect(rightToggle).toHaveAttribute('aria-pressed','true')
  expect(await geometry(page)).toMatchObject({ width:before.width, height:before.height, overflow:0 })
  await page.screenshot({ path:test.info().outputPath('editor-390-inspector.png') })
  await rightToggle.press('Enter')
  await expect(right).toBeHidden()

  // Existing programmatic inspector path (find an actual object, not a DOM mock).
  await toolbar.getByLabel('编辑', { exact:true }).press('Enter')
  await toolbar.getByRole('button', { name:'查找标签' }).press('Enter')
  const find = page.getByRole('dialog', { name:'查找与替换' })
  await expect(find).toBeVisible()
  await find.getByLabel('关键字').fill('box')
  await find.locator('form').getByRole('button', { name:'选择', exact:true }).click()
  await expect(find).toBeHidden()
  await expect(right).toBeVisible()
  await expect(rightToggle).toHaveAttribute('aria-pressed','true')
  await expect.poll(() => drawingPixels(page)).toEqual([[47,111,237,255], [255,255,255,255]])
  expect(await page.evaluate(k => JSON.parse(localStorage.getItem(k)!), layoutKey)).toEqual(desktopLayout)

  await page.setViewportSize({ width:1600, height:900 })
  await expect(left).toBeHidden()
  await expect(right).toBeVisible()
  expect((await right.boundingBox())!.width).toBeCloseTo(375, 0)
  await leftToggle.press('Enter')
  await expect(left).toBeVisible()
  expect((await left.boundingBox())!.width).toBeCloseTo(310, 0)
  expect((await right.boundingBox())!.width).toBeCloseTo(375, 0)
})
