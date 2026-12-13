import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('改变测点或查询失败时，旧图表、表格和统计仍属于上次成功查询', async ({ page }) => {
  const rt=loadRuntime()
  const api=async(path:string,body:unknown)=>{
    const response=await fetch(rt.baseURL+'/api/v1'+path,{method:'POST',headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,'Content-Type':'application/json','X-CSRF-Token':rt.csrf},body:JSON.stringify(body)})
    const json=await response.json();expect(response.ok,JSON.stringify(json)).toBe(true);return json.data
  }
  const conn=await api('/connections',{name:'历史结果快照',protocol:'simulator',options:{}})
  const create=(code:string,type:string,value:number|boolean)=>api('/points',{connectionId:conn.id,code,name:code,type,unit:code==='OLDP'?'℃':'',scanMs:1000,historyMode:'off',historyMs:1000,source:{kind:'constant',value}})
  const old=await create('OLDP','float64',7);await create('NEWP','float64',17)
  await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
  await page.goto(rt.baseURL+'/#/history')
  await page.getByRole('button',{name:'临时查询'}).click()
  const picker=page.getByRole('complementary',{name:'历史测点选择'})
  const oldRow=picker.locator('tr').filter({hasText:'OLDP'}),newRow=picker.locator('tr').filter({hasText:'NEWP'})
  await expect(oldRow).toBeVisible();await expect(newRow).toBeVisible()
  await oldRow.getByRole('button',{name:'选择',exact:true}).click()
  let fail=false
  await page.route('**/api/v1/values/history',async route=>{
    if(fail){await route.fulfill({status:503,json:{error:{code:'HISTORIAN_UNAVAILABLE',message:'历史库不可用'}}});return}
    const body=route.request().postDataJSON();expect(body.pointIds).toEqual([old.id])
    await route.fulfill({json:{data:{nextCursor:'next-page',items:[{pointId:old.id,samples:[{timeMs:Date.parse(body.start)+1000,value:7,quality:'good'}]}]}}})
  })
  await page.getByRole('button',{name:'查询',exact:true}).click()
  await expect(page.getByText(/显示上次成功查询：OLDP/)).toBeVisible()
  await oldRow.getByRole('button',{name:'已选择'}).click()
  await newRow.getByRole('button',{name:'选择',exact:true}).click()
  await expect(page.getByRole('button',{name:'下一页',exact:true})).toBeDisabled()
  await page.getByRole('tab',{name:'数据表'}).click()
  const table=page.locator('.history-table')
  await expect(table).toContainText('OLDP');await expect(table).toContainText('7');await expect(table).not.toContainText('NEWP')
  await page.getByRole('tab',{name:'当前页统计'}).click()
  await expect(page.locator('.stats-entry')).toContainText('OLDP')
  await expect(page.locator('.stats-entry')).not.toContainText('NEWP')
  fail=true;await page.getByRole('button',{name:'查询',exact:true}).click()
  await expect(page.getByRole('alert')).toContainText('历史库不可用')
  await expect(page.locator('.stats-entry')).toContainText('OLDP')
  await page.getByRole('tab',{name:'趋势曲线'}).click()
  await expect(page.locator('.chart-box canvas').first()).toBeVisible()
})
