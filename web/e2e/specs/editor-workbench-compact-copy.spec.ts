import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('工作台只显示有效搜索，画面设置保留必要提示与焦点',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const payload=await r.json();expect(r.ok,JSON.stringify(payload)).toBe(true);return payload.data
 }
 const k='compact-point-'+Date.now().toString(36)
 const c=await api('/connections','POST',{name:k,protocol:'simulator'})
 await api('/points','POST',{connectionId:c.id,name:'搜索验收目标',code:k,historyMode:'off',scanMs:100,type:'float64',source:{kind:'constant',value:3}})
 await api('/points','POST',{connectionId:c.id,name:'不应出现在筛选结果',code:k+'-other',historyMode:'off',scanMs:100,type:'float64',source:{kind:'constant',value:6}})
 const s=await api('/screens','POST',{name:'工作台减字验证',slug:'compact-copy-'+Date.now().toString(36),mode:'editable'})
 await api('/screens/'+s.id+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:300,height:220},layers:[{id:'main'}],objects:[],assets:[]}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#/screens/'+s.id+'/edit')
 const pane=page.getByRole('complementary',{name:'资源面板'})
 await pane.getByRole('tab',{name:'测点',exact:true}).click()
 await expect(pane.getByRole('searchbox',{name:'搜索左侧资源'})).toHaveCount(0)
 await pane.getByRole('textbox',{name:'搜索测点',exact:true}).fill('搜索验收目标')
 await pane.getByRole('button',{name:'搜索',exact:true}).click()
 await expect(pane.getByText('搜索验收目标',{exact:true})).toBeVisible()
 await expect(pane.getByText('不应出现在筛选结果',{exact:true})).toHaveCount(0)
 await pane.getByRole('tab',{name:'组件',exact:true}).click()
 await expect(pane.getByPlaceholder('搜索内置组件')).toBeVisible()
 const button=page.getByRole('button',{name:'画面设置',exact:true})
 await button.click()
 const dialog=page.getByRole('dialog',{name:'画面设置'})
 await expect(dialog.getByRole('spinbutton',{name:'画布宽度'})).toBeFocused()
 const hint='Ctrl + 滚轮缩小可扩展工作区，最大 50000 × 50000。发布按图元范围展示。'
 await expect(dialog.getByText(hint,{exact:true})).toBeVisible()
 for(const name of ['画布宽度','画布高度']){
  const field=dialog.getByRole('spinbutton',{name,exact:true})
  await expect(field).toHaveAttribute('min','1')
  await expect(field).toHaveAttribute('max','50000')
  await expect(field).toHaveAccessibleDescription(hint)
 }
 await expect(dialog.getByRole('combobox',{name:'画面适配'})).toHaveValue('contain')
 await expect(dialog.getByRole('combobox',{name:'画面对齐'})).toHaveValue('center')
 await expect(dialog.getByRole('combobox',{name:'超出画面'})).toHaveValue('auto')
 await expect(dialog.getByText(/保存为 none|应用后可用撤销恢复/)).toHaveCount(0)
 await page.keyboard.press('Escape')
 await expect(dialog).toHaveCount(0)
 await expect(button).toBeFocused()
})
