import { expect, test, type Page } from '@playwright/test'
import { fileURLToPath } from 'node:url'
import { loadRuntime } from '../helpers/runtime'

const file = (name: string) => fileURLToPath(new URL('../../../internal/mgp/testdata/fixtures/' + name, import.meta.url))
async function openImports(page: Page) {
  const runtime = loadRuntime()
  await page.context().addCookies([{name:'session',value:runtime.session,domain:'127.0.0.1',path:'/'}])
  await page.goto(runtime.baseURL+'/#/imports')
  await expect(page.getByRole('heading',{name:'导入任务',exact:true})).toBeVisible()
  return runtime
}
const prepare = (page:Page) => page.getByRole('region',{name:'导入预览',exact:true})
const preview = (page:Page) => page.getByRole('region',{name:'暂存预览',exact:true})
const batches = (page:Page) => page.getByRole('region',{name:'暂存批次',exact:true})
const localOverflow = (page:Page) => page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)

test('窄屏通过中文控件用键盘选择、检查并恢复真实 MGP 暂存批次',async({page})=>{
  await page.setViewportSize({width:390,height:844})
  const runtime=await openImports(page)
  const initial=batches(page)
  const picker=prepare(page).getByRole('button',{name:'选择文件',exact:true})
  await expect(prepare(page)).toContainText('尚未选择文件')
  await expect(prepare(page).getByRole('button',{name:'准备导入',exact:true})).toBeDisabled()
  expect(await localOverflow(page)).toBeLessThanOrEqual(1)
  await expect(picker).toHaveCount(1)
  await picker.focus()
  await expect(picker).toBeFocused()
  const [chooser]=await Promise.all([page.waitForEvent('filechooser'),picker.press('Enter')])
  expect(chooser.isMultiple()).toBe(true)
  await chooser.setFiles(file('fixture_rect.mgp'))
  await expect(prepare(page)).toContainText('fixture_rect.mgp')
  const writes:string[]=[]
  page.on('request',req=>{if(req.method()==='POST'&&new URL(req.url()).pathname.startsWith('/api/v1/'))writes.push(new URL(req.url()).pathname)})
  await prepare(page).getByRole('button',{name:'转换并预览',exact:true}).click()
  const stage=preview(page)
  await expect(stage.getByRole('heading',{name:'fixture_rect.mgp',exact:true})).toBeVisible()
  await expect(stage).toContainText('提交仅生成草稿，不会发布。')
  await expect(stage).toContainText('1 / 1 个画面已选择')
  expect(await stage.locator('.drawing-fields').evaluate(el=>getComputedStyle(el).gridTemplateColumns.split(' ').length)).toBe(1)
  const select=stage.getByRole('checkbox',{name:/选择画面/})
  await select.uncheck()
  await expect(stage).toContainText('0 / 1 个画面已选择')
  await select.check()
  await stage.getByLabel('名称',{exact:true}).fill('合成画面复核')
  await stage.getByLabel('访问标识',{exact:true}).fill('fixture-rect-review')
  await stage.getByLabel('冲突策略（逐画面提交）',{exact:true}).selectOption('overwrite')
  await expect(stage.getByRole('button',{name:'确认创建草稿（整批）'})).toBeDisabled()
  await expect(stage.getByRole('button',{name:'逐画面提交（允许部分成功）'})).toBeEnabled()
  const batchLink=stage.getByRole('link',{name:'打开批次详情'})
  const href=await batchLink.getAttribute('href')
  expect(href).toMatch(/^\/?#\/imports\/[a-f0-9]{32}$/)
  const publicBatchId=href!.split('/').at(-1)!
  await expect(stage.getByRole('link',{name:'下载原始导入文件'})).toHaveAttribute('href','/api/v1/imports/'+publicBatchId+'/original')
  await expect(stage.getByRole('link',{name:'下载导入报告 JSON'})).toHaveAttribute('href','/api/v1/imports/'+publicBatchId+'/report')
  await expect(initial.locator('[aria-current=true]')).toContainText(publicBatchId.slice(0,8))
  expect(await localOverflow(page)).toBeLessThanOrEqual(1)
  await batchLink.click()
  await expect(page).toHaveURL(new URL(href!,runtime.baseURL+'/').href)
  await page.reload()
  await expect(preview(page).getByRole('heading',{name:'fixture_rect.mgp',exact:true})).toBeVisible()
  await expect(batches(page).locator('[aria-current=true]')).toHaveCount(1)
  expect(writes).toEqual(['/api/v1/imports/stage'])
})

test('多文件保留批次结果，且真实画面版本 ZIP 可以回导暂存',async({page})=>{
  const rt=await openImports(page)
  const folder=prepare(page).getByRole('region',{name:'文件与模式',exact:true})
  await folder.getByLabel('选择文件',{exact:true}).setInputFiles([file('fixture_rect.mgp'),file('fixture_line.mgp')])
  await expect(folder).toContainText('已选择 2 个文件')
  await folder.getByRole('button',{name:'转换并预览',exact:true}).click()
  const results=batches(page).getByRole('table',{name:'本次多文件暂存结果'})
  await expect(results.getByRole('row',{name:/fixture_rect\.mgp.*已暂存/})).toBeVisible()
  await expect(results.getByRole('row',{name:/fixture_line\.mgp.*已暂存/})).toBeVisible()
  const api=async(path:string,body?:unknown)=>{
    const res=await fetch(rt.baseURL+'/api/v1'+path,{method:body===undefined?'GET':'POST',headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
      ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
    expect(res.ok,path).toBe(true)
    return res
  }
  const seed=(await (await api('/screens/'+rt.screenId)).json()).data
  const zipped=await api('/screens/'+rt.screenId+'/export',{versionId:seed.publishedVersionId})
  const buffer=Buffer.from(await zipped.arrayBuffer())
  expect(buffer.subarray(0,2).toString()).toBe('PK')
  const version=prepare(page).getByRole('region',{name:'回导版本 ZIP',exact:true})
  const choose=version.getByRole('button',{name:'选择版本 ZIP',exact:true})
  await expect(version.getByRole('button',{name:'暂存回导版本',exact:true})).toBeDisabled()
  await expect(choose).toHaveCount(1)
  await choose.focus()
  const [chooser]=await Promise.all([page.waitForEvent('filechooser'),choose.press('Space')])
  expect(chooser.isMultiple()).toBe(false)
  await chooser.setFiles({name:'synthetic-version.zip',mimeType:'application/zip',buffer})
  await expect(version).toContainText('synthetic-version.zip')
  const accepted=page.waitForResponse(res=>new URL(res.url()).pathname==='/api/v1/imports/version'&&res.request().method()==='POST')
  await version.getByRole('button',{name:'暂存回导版本',exact:true}).click()
  const stagedResponse=await accepted
  expect(stagedResponse.ok()).toBe(true)
  const importedId=(await stagedResponse.json()).data.batchId as string
  expect(importedId).toMatch(/^[a-f0-9]{32}$/)
  await expect(preview(page)).toContainText('提交仅生成草稿，不会发布。')
  await expect(preview(page).getByRole('link',{name:'打开批次详情'})).toHaveAttribute('href',new RegExp('#/imports/'+importedId+'$'))
  const current=batches(page).locator('[aria-current=true]')
  await expect(current).toHaveCount(1)
  await expect(current).toContainText(importedId.slice(0,8))
  const after=(await (await api('/screens/'+rt.screenId)).json()).data
  expect(after.publishedVersionId).toBe(seed.publishedVersionId)
})
