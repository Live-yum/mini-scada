import {expect,test,type Page} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

async function visit(page:Page,path:string){
 const rt=loadRuntime()
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+path)
}

test('固定北京时间、历史连接未提交输入、限制就地反馈和账号入口',async({page})=>{
 await visit(page,'/settings/general')
 await expect(page.getByText('北京时间',{exact:true})).toBeVisible()
 await expect(page.getByRole('button',{name:'保存时区'})).toHaveCount(0)
 await visit(page,'/settings/status')
 await expect(page.getByText('系统运行状态')).toBeVisible()
 await expect(page.locator('main')).not.toContainText(/MGP 转换能力|已持久化的计数|资源与原件回收/)
 await visit(page,'/settings/historian')
 const host=page.getByLabel('主机',{exact:true})
 await expect(page.getByRole('button',{name:'刷新状态'})).toBeEnabled()
 await host.fill('local-test.invalid')
 await page.getByRole('button',{name:'刷新状态'}).click()
 await expect(page.getByRole('button',{name:'刷新状态'})).toBeEnabled()
 await expect(host).toHaveValue('local-test.invalid')
 await page.getByRole('button',{name:'取消修改'}).click()
 await expect(host).not.toHaveValue('local-test.invalid')
 await visit(page,'/settings/limits')
 await page.getByLabel('归档条目上限（条）').fill('1')
 await expect(page.getByText('请输入 100–10000 条')).toBeVisible()
 await page.locator('.app-user').click()
 await page.locator('#account-menu').getByRole('link',{name:'管理员安全'}).click()
 await expect(page.getByRole('heading',{name:'修改管理员密码'})).toBeVisible()
})

test('备份完成后才可选择恢复，未确认时不能提交',async({page})=>{
 await visit(page,'/settings/backup')
 await page.getByRole('button',{name:'创建完整备份'}).click()
 const restore=page.getByRole('button',{name:'恢复到新目录'}).first()
 await expect(page.locator('tr').filter({has:restore}).locator('.tag').first()).toHaveText(/已完成|失败/,{timeout:25000})
 await expect(page.locator('tr').filter({has:restore}).first()).toContainText('已完成',{timeout:1000})
 await expect(restore).toBeEnabled()
 await restore.click()
 const dialog=page.getByRole('dialog',{name:'恢复备份到新目录'})
 await expect(dialog.getByRole('button',{name:'确认恢复'})).toBeDisabled()
 await dialog.getByRole('button',{name:'取消'}).click()
 await expect(dialog).toHaveCount(0)
})

test('操作记录按对象和结果跨页，临时趋势不写入组',async({page})=>{
 await visit(page,'/settings/logs')
 const id=loadRuntime().screenId
 await page.getByLabel('对象标识',{exact:true}).fill(id)
 await page.getByLabel('操作结果',{exact:true}).selectOption('success')
 const done=page.waitForResponse(r=>r.url().includes('/audit?')&&r.url().includes('objectId='+id))
 await page.getByRole('button',{name:'跨页查询'}).click()
 const data=(await (await done).json()).data
 expect(data.items.length).toBeGreaterThan(0)
 expect(data.items.every((i:any)=>i.objectId===id&&i.outcome==='success')).toBeTruthy()
 const writes:string[]=[]
 page.on('request',r=>{if(r.method()!=='GET'&&r.url().includes('trend-groups'))writes.push(r.method())})
 await visit(page,'/history')
 await page.getByRole('button',{name:'临时查询',exact:true}).click()
 await expect(page.getByText('请先在左侧选择测点')).toBeVisible()
 await page.getByRole('button',{name:'关闭临时查询'}).click()
 await expect(page.getByRole('button',{name:'临时查询',exact:true})).toBeVisible()
 expect(writes).toEqual([])
})

test('七个设置页在常用屏宽内完整显示',async({page},info)=>{
 for(const width of [1440,1024]){
  await page.setViewportSize({width,height:850})
  for(const section of ['general','historian','limits','status','logs','backup','security']){
   await visit(page,'/settings/'+section)
   const panel=page.locator('.settings-page .panel').first()
   await expect(panel).toBeVisible()
   await page.evaluate(()=>document.fonts.ready)
   expect(await page.locator('.settings-page').evaluate(el=>el.scrollWidth-el.clientWidth),section).toBeLessThanOrEqual(1)
   await page.screenshot({path:info.outputPath(section+width+'.png')})
  }
 }
})
