import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test.beforeEach(async({page})=>{
 const rt=loadRuntime()
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
})

test('恢复备份弹窗仅循环保留窗口内键盘焦点，Escape 关闭并返还焦点',async({page})=>{
 const {baseURL}=loadRuntime()
 const id='a'.repeat(32)
 let restoreRequests=0
 await page.route('**/api/v1/backups',route=>route.fulfill({json:{data:{total:1,items:[{id,status:'completed',kind:'full',createdMs:1_800_000_000_000,sizeBytes:512}]}}}))
 await page.route('**/api/v1/backups/'+id+'/restore',route=>{restoreRequests++;return route.abort()})
 await page.setViewportSize({width:390,height:760})
 await page.goto(baseURL+'/#/settings/backup')
 const opener=page.getByRole('button',{name:'恢复到新目录',exact:true})
 await opener.focus()
 await page.keyboard.press('Enter')
 const dialog=page.getByRole('dialog',{name:'恢复备份到新目录',exact:true})
 await expect(dialog).toBeVisible()
 await expect(dialog.getByRole('button',{name:'关闭',exact:true})).toBeFocused({timeout:1500})
 await expect(dialog.getByRole('button',{name:'确认恢复',exact:true})).toBeDisabled()
 const failure=()=>dialog.evaluate(node=>document.activeElement!==document.body&&!node.contains(document.activeElement))
 for(let i=0;i<7;i++){await page.keyboard.press('Tab');expect(await failure()).toBe(false)}
 for(let i=0;i<7;i++){await page.keyboard.press('Shift+Tab');expect(await failure()).toBe(false)}
 await page.keyboard.press('Escape')
 await expect(dialog).toHaveCount(0)
 await expect(opener).toBeFocused()
 expect(restoreRequests).toBe(0)
})

test('导入限制错误留在所属字段且不改变相邻输入位置',async({page})=>{
 const {baseURL}=loadRuntime()
 await page.setViewportSize({width:1600,height:900})
 await page.goto(baseURL+'/#/settings/limits')
 const archive=page.getByRole('spinbutton',{name:'归档上限（MB）',exact:true})
 const json=page.getByRole('spinbutton',{name:'单 JSON 上限（MB）',exact:true})
 await expect(archive).toBeVisible()
 const original=(await json.boundingBox())!
 await archive.fill('51')
 const hint=page.getByText('归档上限为 1–50 MB',{exact:true})
 await expect(hint).toBeVisible()
 expect(await archive.getAttribute('aria-invalid')).toBe('true')
 await expect(archive).toHaveAccessibleDescription('归档上限为 1–50 MB')
 const changed=(await json.boundingBox())!
 expect(changed.x).toBe(original.x)
 expect(changed.y).toBe(original.y)
 await archive.fill('50')
 await expect(hint).not.toBeVisible()
 await expect(archive).not.toHaveAttribute('aria-invalid','true')
})

test('设置与备份显示真实的保存、排队反馈而不宣称备份已经完成',async({page})=>{
 const {baseURL}=loadRuntime()
 const id='b'.repeat(32)
 const patch:any[]=[]
 let created=false
 await page.route('**/api/v1/settings',route=>{
  if(route.request().method()!=='PATCH')return route.fallback()
  const input=route.request().postDataJSON()
  patch.push(input)
  return route.fulfill({json:{data:{version:1,settings:{timezone:'UTC',historyRetentionDays:42,importLimits:{maxArchiveMB:49,maxJsonMB:16,maxEntries:10000}}}}})
 })
 await page.route('**/api/v1/backups',route=>{
  if(route.request().method()==='POST'){
   created=true
   return route.fulfill({json:{data:{id,status:'queued',kind:'full'}}})
  }
  return route.fulfill({json:{data:{total:Number(created),items:created?[{id,status:'queued',kind:'full',createdMs:1_800_000_000_000}]:[]}}})
 })
 const visibleFeedback=async(text:RegExp)=>{
  const notice=page.getByText(text)
  await expect(notice).toBeAttached()
  expect(await notice.evaluate(el=>el.clientWidth>1&&el.clientHeight>1)).toBe(true)
  await expect(page.getByRole('status').filter({hasText:text})).toBeVisible()
 }
 await page.goto(baseURL+'/#/settings/historian')
 await page.getByRole('spinbutton',{name:'历史保留天数（天）',exact:true}).fill('42')
 await page.getByRole('button',{name:'保存保留天数'}).click()
 await visibleFeedback(/历史保留天数已保存/)
 await page.goto(baseURL+'/#/settings/limits')
 await page.getByRole('spinbutton',{name:'归档上限（MB）',exact:true}).fill('49')
 await page.getByRole('button',{name:'保存导入限制'}).click()
 await visibleFeedback(/导入限制已保存/)
 expect(patch.map(input=>[input.historyRetentionDays,input.importLimits?.maxArchiveMB])).toEqual([[42,undefined],[undefined,49]])
 await page.goto(baseURL+'/#/settings/backup')
 await page.getByRole('button',{name:'创建完整备份'}).click()
 await visibleFeedback(/备份任务已创建.*排队中/)
 await expect(page.getByRole('row').filter({hasText:id.slice(0,8)})).toContainText('排队中')
 await expect(page.getByRole('button',{name:'下载 ZIP'})).toBeDisabled()
})
