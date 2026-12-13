import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('工作台保留报警规则启停配置，活动报警不被停用伪造恢复',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(method==='GET'?{}:{'X-CSRF-Token':rt.csrf}),...(body===undefined?{}:{'Content-Type':'application/json'})},
   body:body===undefined?undefined:JSON.stringify(body)})
  const j=await r.json();expect(r.ok,JSON.stringify(j)).toBe(true);return j.data
 }
 const code='alarm-life-'+Date.now().toString(36)
 const c=await api('/connections','POST',{name:code,protocol:'simulator'})
 const p=await api('/points','POST',{connectionId:c.id,code,name:'规则启停仿真',type:'float64',scanMs:100,historyMode:'off',source:{kind:'constant',value:14}})
 const rule=await api('/alarms/rules','POST',{pointId:p.id,comparator:'high',threshold:10})
 const root='/alarms/rules/'+rule.id
 const readRule=async()=>(await api('/alarms/rules?pointId='+p.id)).rules[0]
 const readEvents=async()=>(await api(root+'/events')).items
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#/alarms')
 const button=(name:string)=>page.getByRole('button',{name,exact:true})
 const choose=()=>page.getByRole('button',{name:new RegExp(code+'.*高限 10')}).click()
 await choose()
 await button('停用规则').click()
 await expect(page.getByRole('status')).toContainText('历史事件保留')
 await expect.poll(async()=>(await readRule()).configurationVersion).toBe('2')
 await page.reload()
 await choose()
 await expect(button('启用规则')).toBeVisible()
 await api('/connections/'+c.id+'/start','POST')
 await page.waitForTimeout(700)
 expect(await readEvents()).toEqual([])
 await button('启用规则').click()
 await expect.poll(async()=>(await readEvents())[0]?.kind).toBe('activated')
 await button('停用规则').click()
 await expect(page.getByRole('alert')).toContainText('报警仍激活')
 expect((await readRule()).enabled).toBe(true)
 expect((await readEvents()).map((item:any)=>item.kind)).toEqual(['activated'])
})
