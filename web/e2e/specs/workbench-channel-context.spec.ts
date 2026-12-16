import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('切换设备视图和测点维护后，保留通道选择、分组、筛选及第二页',async({page})=>{
  test.setTimeout(120_000)
  const {baseURL:base,session,csrf}=loadRuntime()
  const api=async(path:string,body:unknown)=>{
    const r=await fetch(base+'/api/v1'+path,{method:'POST',headers:{Origin:base,Cookie:'session='+session,
      'Content-Type':'application/json','X-CSRF-Token':csrf},body:JSON.stringify(body)})
    const j=await r.json()
    expect(r.ok,JSON.stringify(j)).toBe(true)
    return j.data
  }
  const channel=await api('/connections',{name:'验收通道 主',groupName:'运行分组',protocol:'simulator',options:{}})
  await api('/connections',{name:'验收通道 备用',groupName:'折叠分组',protocol:'simulator',options:{}})
  for(let n=1;n<=51;n++){
    const ix=String(n).padStart(3,'0')
    await api('/points',{connectionId:channel.id,code:'AICTX-'+ix,name:'验收点位 '+ix,deviceLabel:'测试工段',
      type:'float64',scanMs:1000,historyMode:'off',historyMs:1000,source:{kind:'constant',value:n}})
  }
  await page.context().addCookies([{name:'session',value:session,domain:'127.0.0.1',path:'/'}])
  const writes:string[]=[]
  page.on('request',r=>{if(r.method()==='POST'&&/\/connections\/[^/]+\/(start|stop|restart)$/.test(new URL(r.url()).pathname))writes.push(r.url())})
  await page.goto(base+'/#/connections/'+channel.id+'?treeQ='+encodeURIComponent('验收通道')+'&channelTab=points&pointsPage=2&pointsQ=AICTX')
  const tree=page.getByRole('complementary',{name:'连接树'})
  const filter=tree.getByRole('searchbox')
  const folded=tree.locator('details').filter({has:page.getByText('折叠分组',{exact:true})})
  const tabs=()=>page.getByRole('tablist',{name:'通道详情'})
  const anyPointRow=page.getByRole('row').filter({hasText:/AICTX-\d{3}/})
  let pointCode=''
  const assertContext=async()=>{
    await expect(filter).toHaveValue('验收通道')
    await expect(tabs().getByRole('tab',{name:'点位',exact:true})).toHaveAttribute('aria-selected','true')
    await expect(page.getByLabel('搜索本连接点位代码或名称')).toHaveValue('AICTX')
    await expect(page.getByText('共 51 个点位 · 第 2 / 2 页',{exact:true})).toBeVisible({timeout:25_000})
    await expect(anyPointRow).toHaveCount(1)
    if(!pointCode)pointCode=await anyPointRow.getByRole('cell').first().innerText()
    await expect(anyPointRow.getByRole('cell').first()).toHaveText(pointCode)
    await expect(folded).not.toHaveAttribute('open','')
  }
  await expect(tabs().getByRole('tab',{name:'点位',exact:true})).toBeVisible({timeout:25_000})
  await expect(folded.locator('summary')).toBeVisible({timeout:25_000})
  await folded.locator('summary').click()
  await assertContext()
  await page.getByRole('button',{name:'通道视图',exact:true}).click()
  await assertContext()
  await page.getByRole('button',{name:'全部连接',exact:true}).click()
  await expect(page.getByRole('heading',{name:'全部连接',exact:true})).toBeVisible()
  await page.getByRole('button',{name:'通道视图',exact:true}).click()
  await assertContext()
  await page.getByRole('navigation',{name:'接入视图'}).getByRole('link',{name:'设备视图',exact:true}).click()
  await expect(page.getByRole('heading',{name:'设备视图',exact:true})).toBeVisible()
  await page.locator('.page-head').getByRole('link',{name:'通道视图',exact:true}).click()
  await assertContext()
  await anyPointRow.getByRole('link',{name:'在测点管理中维护',exact:true}).click()
  const editor=page.getByRole('dialog',{name:'编辑测点',exact:true})
  await expect(editor.getByRole('heading',{name:'编辑测点',exact:true})).toBeVisible()
  await expect(page.getByLabel('按连接筛选')).toHaveValue(channel.id)
  await editor.getByRole('button',{name:'关闭',exact:true}).click()
  await expect(editor).toHaveCount(0)
  await expect(page.getByRole('heading',{name:'测点管理',exact:true})).toBeFocused()
  await page.getByRole('link',{name:'返回通道点位',exact:true}).click()
  await assertContext()
  await expect(page.locator('.access-tools a[href="/api/v1/points/export.xlsx"]')).toHaveCount(0)
  await page.getByRole('link',{name:'打开点表导入',exact:true}).click()
  await expect(page.getByRole('heading',{name:'点表导入',exact:true})).toBeVisible()
  await page.getByRole('link',{name:'返回通道点位',exact:true}).click()
  await assertContext()
  expect(writes).toEqual([])
})
