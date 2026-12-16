import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('发布页只有一个免登录访问入口，复用可键盘操作的授权弹窗', async ({page}, info) => {
 const rt=loadRuntime()
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.setViewportSize({width:390,height:760})
 await page.goto(rt.baseURL+'/#/screens/'+rt.screenId+'/versions')
 const open=page.getByRole('button',{name:'免登录访问',exact:true})
 await expect(open).toHaveCount(1)
 await expect(page.getByRole('button',{name:'生成免登录链接'})).toHaveCount(0)
 await expect(page.getByRole('button',{name:'查看发布快照'})).toBeVisible()
 await open.focus()
 await page.keyboard.press('Enter')
 const dialog=page.getByRole('dialog',{name:'免登录访问 · 浏览器验收'})
 await expect(dialog).toBeVisible()
 await expect(dialog.getByRole('button',{name:'关闭免登录访问'})).toBeFocused()
 await expect(dialog.getByRole('button',{name:'生成免登录链接'})).toBeEnabled()
 await page.keyboard.press('Escape')
 await expect(dialog).toHaveCount(0)
 await expect(open).toBeFocused()
 await page.setViewportSize({width:1536,height:880})
 await expect(page.getByRole('button',{name:'发布草稿'})).toBeInViewport()
})
