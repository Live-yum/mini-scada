import {test,expect} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('built-in catalog favorites survive reload without changing the drawing',async({page})=>{
 const rt=loadRuntime()
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 const edits:string[]=[]
 page.on('request',r=>{
  if(r.method()!=='GET' && r.url().includes('/api/v1/screens/'))edits.push(r.method()+' '+r.url())
 })
 await page.goto(rt.baseURL+'/#/screens/'+rt.screenId+'/edit')
 const resource=page.getByRole('complementary',{name:'资源面板'})
 async function components(){
  const tab=resource.getByRole('tab',{name:'组件',exact:true})
  await tab.click()
 }
 const directory=resource.getByRole('navigation',{name:'组件目录'})
 const favorites=directory.getByRole('button',{name:'收藏',exact:true})
 const pump=resource.locator('[data-catalog-key="pump"]')
 const valve=resource.locator('[data-catalog-key="valve"]')
 await components()
 await expect(pump).toBeVisible()
 await expect(valve).toBeVisible()
 await resource.getByRole('button',{name:'收藏 泵',exact:true}).click()
 await expect(resource.getByRole('button',{name:'取消收藏 泵',exact:true})).toHaveAttribute('aria-pressed','true')
 await favorites.click()
 await expect(pump).toBeVisible()
 await expect(valve).toHaveCount(0)
 const search=resource.getByPlaceholder('搜索内置组件')
 await search.fill('阀')
 await expect(pump).toHaveCount(0)
 await search.fill('泵')
 await expect(pump).toBeVisible()
 await page.reload()
 await components()
 await expect(resource.getByRole('button',{name:'取消收藏 泵',exact:true})).toBeVisible()
 await favorites.click()
 await expect(pump).toBeVisible()
 await resource.getByRole('button',{name:'取消收藏 泵',exact:true}).click()
 await expect(resource.getByText('暂无收藏组件。',{exact:true})).toBeVisible()
 await expect(pump).toHaveCount(0)
 expect(edits).toEqual([])
})
