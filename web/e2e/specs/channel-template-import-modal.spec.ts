import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('通道模板可关闭预览，提交期间不可关闭，重试后显示创建结果', async ({ page }) => {
  const rt = loadRuntime()
  await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
  const row = {name:'合成 Modbus 通道',host:'127.0.0.1',port:1502,timeoutMs:500,enabled:false,status:'ready'}
  const file = {name:'synthetic.xlsx',mimeType:'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',buffer:Buffer.from('synthetic')}
  let previews = 0
  let writes = 0
  let finishPreview = () => {}
  let finishFirstWrite = () => {}
  const heldPreview = new Promise<void>(resolve => { finishPreview = resolve })
  const heldFirstWrite = new Promise<void>(resolve => { finishFirstWrite = resolve })

  await page.route('**/api/v1/connection-imports/preview', async route => {
    expect(route.request().method()).toBe('POST')
    previews++
    await heldPreview
    await route.fulfill({json:{data:{rows:[row],errors:0,ready:true}}})
  })
  await page.route('**/api/v1/connection-imports/commit', async route => {
    expect(route.request().method()).toBe('POST')
    expect(route.request().postDataJSON()).toEqual({rows:[row]})
    if (++writes === 1) {
      await heldFirstWrite
      await route.fulfill({status:503,json:{error:{message:'合成提交失败'}}})
    } else {
      await route.fulfill({json:{data:{created:1,skipped:0,results:[row]}}})
    }
  })
  await page.setViewportSize({width:390,height:820})
  await page.goto(rt.baseURL + '/#/connections')
  const entry = page.getByRole('button',{name:'导入通道',exact:true})
  const dialog = page.getByRole('dialog',{name:'通道模板导入（Modbus TCP）',exact:true})
  const picker = dialog.getByLabel('选择文件')
  const inspect = dialog.getByRole('button',{name:'预览',exact:true})
  const close = dialog.getByRole('button',{name:'关闭导入通道',exact:true})
  const submit = dialog.getByRole('button',{name:'确认创建',exact:true})
  await entry.click()
  await expect(picker).toBeFocused()
  await picker.setInputFiles(file)
  await inspect.click()
  try {
    await expect.poll(()=>previews).toBe(1)
    await expect(dialog.getByText('正在预览…')).toBeVisible()
    await page.keyboard.press('Escape')
    await expect(dialog).toBeHidden()
    await expect(entry).toBeFocused()
    await entry.click()
    await expect(inspect).toBeDisabled()
    expect(writes).toBe(0)
  } finally { finishPreview() }

  await expect(dialog.getByRole('checkbox',{name:'选择通道 '+row.name})).toBeChecked()
  await expect(submit).toBeEnabled()
  page.once('dialog', browserDialog => browserDialog.dismiss())
  await submit.click()
  await expect(submit).toBeEnabled()
  expect(writes).toBe(0)

  page.once('dialog', browserDialog => browserDialog.accept())
  await submit.click()
  try {
    await expect.poll(()=>writes).toBe(1)
    await expect(close).toBeDisabled()
    await expect(submit).toBeDisabled()
    await expect(picker).toBeDisabled()
    await expect(dialog.getByText('正在创建通道…')).toBeVisible()
    await page.keyboard.press('Escape')
    await page.mouse.click(1,1)
    await expect(dialog).toBeVisible()
  } finally { finishFirstWrite() }

  await expect(dialog.getByRole('alert')).toHaveText('合成提交失败')
  await expect(submit).toBeEnabled()
  await expect(close).toBeEnabled()
  expect(writes).toBe(1)
  page.once('dialog',browserDialog=>browserDialog.accept())
  await submit.click()
  await expect(dialog.getByRole('status')).toHaveText('已创建 1 条，跳过 0 条')
  await expect(picker).toHaveValue('')
  expect(previews).toBe(1)
  expect(writes).toBe(2)
  await page.keyboard.press('Escape')
  await expect(dialog).toBeHidden()
  await expect(entry).toBeFocused()
})
