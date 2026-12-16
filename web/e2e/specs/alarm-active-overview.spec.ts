import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('当前报警按等级查看，确认后仍显示，筛选并跳到历史事件',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const response=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
    ...(method==='GET'?{}:{'X-CSRF-Token':rt.csrf}),...(body===undefined?{}:{'Content-Type':'application/json'})},
   body:body===undefined?undefined:JSON.stringify(body)})
  const json=await response.json();expect(response.ok,JSON.stringify(json)).toBe(true);return json.data
 }
 const key='alarm-overview-'+Date.now().toString(36)
 const c=await api('/connections','POST',{name:key,protocol:'simulator'})
 const p=await api('/points','POST',{connectionId:c.id,code:key,name:'概览仿真测点',type:'float64',historyMode:'off',scanMs:100,source:{kind:'constant',value:14}})
 const rules=await Promise.all(['info','warning','critical'].map(severity=>api('/alarms/rules','POST',{pointId:p.id,comparator:'high',threshold:10,severity})))
 await api('/connections/'+c.id+'/start','POST')
 await expect.poll(async()=>(await api('/alarms/active')).items.filter((row:any)=>row.pointId===p.id).length).toBe(3)
 await api('/alarms/rules/'+rules[2].id+'/activations/1/ack','POST')
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#/alarms')
 await page.getByText('当前报警',{exact:true}).click()
 const overview=page.getByRole('region',{name:'当前报警总览'})
 const table=overview.getByRole('table',{name:'活动报警列表'})
 const own=table.locator('tbody tr').filter({hasText:key})
 await expect(own.locator('[data-severity]')).toHaveText(['严重','预警','提示'])
 await expect(overview.getByText(/当前筛选 · 已加载 \d+ 条/)).toBeVisible()
 await expect(own.first()).toContainText('已确认，仍在报警')
 await overview.getByRole('combobox',{name:'等级'}).selectOption('critical')
 await overview.getByRole('combobox',{name:'确认'}).selectOption('pending')
 await expect(own).toHaveCount(0)
 await overview.getByRole('combobox',{name:'确认'}).selectOption('acknowledged')
 await expect(own.getByText('已确认，仍在报警')).toBeVisible()
 await own.getByRole('button',{name:'查看事件'}).click()
 const events=page.getByRole('table',{name:'事件历史'})
 await expect(events.getByText('触发',{exact:true})).toBeVisible()
 await expect(events.getByText('已确认',{exact:true})).toHaveCount(2)
 await expect(events.getByText('恢复',{exact:true})).toHaveCount(0)
 const filter=page.getByRole('combobox',{name:'历史状态',exact:true})
 await expect(filter).toHaveAccessibleDescription(/仅筛选已加载事件/)
 await filter.selectOption('recovered')
 await expect(page.getByText('当前筛选在已加载事件中无匹配',{exact:true})).toBeVisible()
 await expect(page.getByText(/显示 0 \/ 已加载/)).toBeVisible()
})
