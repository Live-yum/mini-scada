import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

function sessionAPI(){
  const {baseURL:base,session,csrf}=loadRuntime()
  const api=async(path:string,method='GET',body?:unknown)=>{
    const response=await fetch(base+'/api/v1'+path,{method,headers:{Origin:base,Cookie:'session='+session,
      'Content-Type':'application/json','X-CSRF-Token':csrf},body:body===undefined?undefined:JSON.stringify(body)})
    const result=await response.json()
    expect(response.ok,method+' '+path+' '+JSON.stringify(result)).toBe(true)
    return result.data
  }
  return {base,session,api}
}

test('CSV 预检定位错误列，关闭或更换不提交，确认成功后返回原通道',async({page})=>{
  const {base,session,api}=sessionAPI()
  const key=Date.now().toString(36),name='导入验收 '+key,code='PRECHECK.'+key
  const channel=await api('/connections','POST',{name,protocol:'simulator',options:{}})
  await page.context().addCookies([{name:'session',value:session,domain:'127.0.0.1',path:'/'}])
  await page.goto(base+'/#/points?channelId='+channel.id+'&channelTab=points&pointsQ='+code)
  await page.locator('.page-head').getByRole('link',{name:'点表导入',exact:true}).click()
  const file=page.getByLabel('选择文件')
  const header='connection,device,code,name,address,type,unit,aliases,scan_ms,history_mode,history_ms,deadband,scale,offset,invert,enabled,protocol_options_json'
  const csv=(scan:string)=>Buffer.from(header+'\n'+[name,'',code,'压力','', 'float64','kPa','',scan,'off','10000','0','1','0','false','true','"{""kind"":""constant"",""value"":42}"'].join(',')+'\n')
  const list=()=>api('/points?connectionId='+channel.id)
  const choose=(scan:string)=>file.setInputFiles({name:'points.csv',mimeType:'text/csv',buffer:csv(scan)})
  const preview=()=>page.getByRole('button',{name:'预览',exact:true}).click()
  const table=page.getByRole('table',{name:'导入预检明细'})
  const writeRequests:string[]=[]
  page.on('request',r=>{if(r.method()==='POST'&&r.url().endsWith('/commit'))writeRequests.push(r.url())})

  await expect(page.getByRole('link',{name:'XLSX 模板'})).toBeVisible()
  await expect(page.getByLabel('Modbus 寄存器基准')).toHaveCount(0)
  await choose('wrong');await preview()
  await expect(table.getByRole('cell',{name:'scan_ms',exact:true})).toBeVisible()
  await expect(page.getByRole('button',{name:'确认导入'})).toBeDisabled()
  await page.getByRole('button',{name:'关闭预览'}).click()
  await expect(table).toHaveCount(0)
  expect((await list()).total).toBe(0)
  await choose('wrong');await preview()
  await expect(table.getByRole('cell',{name:'scan_ms',exact:true})).toBeVisible()
  await choose('1000')
  await expect(table).toHaveCount(0)
  await preview()
  await expect(table.getByRole('cell',{name:'待提交',exact:true})).toBeVisible()
  expect((await list()).total).toBe(0)
  expect(writeRequests).toHaveLength(0)

  page.once('dialog',dialog=>dialog.dismiss())
  await page.getByRole('button',{name:'确认导入'}).click()
  expect((await list()).total).toBe(0)
  expect(writeRequests).toHaveLength(0)

  page.once('dialog',dialog=>dialog.accept())
  await page.getByRole('button',{name:'确认导入'}).click()
  await expect(page.getByText('已创建 1 条，跳过 0 条')).toBeVisible()
  expect(writeRequests).toHaveLength(1)
  expect((await list()).total).toBe(1)
  await page.getByRole('link',{name:'返回通道点位'}).click()
  await expect(page.getByRole('tab',{name:'点位',exact:true})).toHaveAttribute('aria-selected','true')
  await expect(page.getByLabel('搜索本连接点位代码或名称')).toHaveValue(code)
})

test('两台设备各三点，切换范围清空选择，标签改名不跳到其他设备',async({page})=>{
  const {base,session,api}=sessionAPI()
  const key=Date.now().toString(36),a='一号泵 '+key,b='二号泵 '+key
  const channel=await api('/connections','POST',{name:'设备验收 '+key,protocol:'simulator',options:{}})
  for(const [label,segment] of [[a,'A'],[b,'B']]){
    for(let i=1;i<=3;i++){
      await api('/points','POST',{connectionId:channel.id,deviceLabel:label,code:'SCOPE.'+key+'.'+segment+i,
        name:segment+' 测点 '+i,type:'float64',scanMs:1000,historyMode:'off',source:{kind:'constant',value:i}})
    }
  }
  await page.context().addCookies([{name:'session',value:session,domain:'127.0.0.1',path:'/'}])
  await page.goto(base+'/#/points?channelId='+channel.id+'&channelTab=points')
  const filter=page.getByLabel('按设备筛选')
  const codeRows=page.getByRole('row').filter({hasText:'SCOPE.'+key})
  await expect(filter.getByRole('option',{name:new RegExp(a)})).toBeAttached()
  await filter.selectOption(a)
  await expect(codeRows).toHaveCount(3)
  await expect(codeRows.first()).toContainText('A 测点')
  await page.getByLabel('本页全选').check()
  await expect(page.getByText(/已选 3 个/)).toBeVisible()
  await filter.selectOption(b)
  await expect(page.getByText('范围已变更，原选择已清空')).toBeVisible()
  await expect(page.getByRole('button',{name:'批量启用'})).toBeDisabled()
  await expect(codeRows).toHaveCount(3)
  await expect(codeRows.first()).toContainText('B 测点')

  await page.goto(base+'/#/devices')
  const search=page.getByLabel('搜索设备标签')
  await search.fill(a)
  await page.getByRole('button',{name:new RegExp(a)}).click()
  await expect(page.getByRole('heading',{name:a,exact:true})).toBeVisible()
  await expect(codeRows).toHaveCount(3)
  await search.fill(b)
  await expect(page.getByRole('button',{name:new RegExp(b)})).toBeVisible()
  await expect(page.getByRole('heading',{name:a,exact:true})).toBeVisible()
  await expect(codeRows).toHaveCount(3)

  const selectedRows=await api('/points?connectionId='+channel.id+'&deviceLabel='+encodeURIComponent(a))
  const first=(selectedRows.items as {id:string;version:number}[]).map(({id,version})=>({id,version}))
  expect(first).toHaveLength(3)
  await api('/points/batch','POST',{points:first,deviceLabel:'改名 '+key})
  await page.getByRole('button',{name:'刷新测点',exact:true}).click()
  await expect(page.getByText('原标签「'+a+'」已无关联测点，请重新选择设备。')).toBeVisible()
  await expect(page.getByRole('heading',{name:b,exact:true})).toHaveCount(0)
  await expect(codeRows).toHaveCount(0)
})

test('251 个标签可完整翻页，全局按测点数排序且保留选中设备',async({page})=>{
  const {base,session,api}=sessionAPI()
  const prefix='Page-'+Date.now().toString(36)+'-'
  const channel=await api('/connections','POST',{name:prefix,protocol:'simulator',options:{}})
  const label=(i:number)=>prefix+String(i).padStart(3,'0')
  const add=(i:number,extra=false)=>api('/points','POST',{connectionId:channel.id,deviceLabel:label(i),
    code:label(i)+(extra?'-extra':''),name:label(i),type:'float64',enabled:false,scanMs:1000,
    historyMode:'off',source:{kind:'constant',value:i}})
  for(let i=1;i<=251;i++) await add(i)
  await add(251,true)

  await page.context().addCookies([{name:'session',value:session,domain:'127.0.0.1',path:'/'}])
  await page.goto(base+'/#/devices')
  const list=page.getByRole('complementary',{name:'设备列表'})
  const rows=list.locator('.tree-row')
  await page.getByLabel('搜索设备标签').fill(prefix)
  await expect(list).toContainText('共 251 个')
  const next=list.getByRole('button',{name:'下一页'})
  const seen:string[]=[]
  for(let p=0;p<6;p++){
    await expect(rows.first()).toContainText(label(p*50+1))
    await expect(rows).toHaveCount(p<5?50:1)
    seen.push(...await rows.locator('span:first-child').allTextContents())
    if(p<5)await next.click()
  }
  expect(seen).toEqual(Array.from({length:251},(_,i)=>label(i+1)))
  await expect(next).toBeDisabled()
  await rows.first().click()
  const heading=page.getByRole('heading',{name:label(251),exact:true})
  await expect(heading).toBeVisible()
  await list.getByLabel('设备排序').selectOption('points')
  await expect(rows.first()).toContainText(label(251))
  await expect(rows.nth(1)).toContainText(label(1))
  await expect(heading).toBeVisible()
  await next.click()
  await expect(rows.first()).toContainText(label(50))
  await expect(heading).toBeVisible()
})
