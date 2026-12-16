import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

function gate() {
  let release = () => {}
  const open = new Promise<void>(resolve => { release = resolve })
  return {open,release}
}

test('连接状态事件筛选隔离旧响应和游标，失败保留同筛选的上一页并重试原请求', async ({page}) => {
  const rt=loadRuntime()
  const cursorWait=gate()
  const requests:Array<{state:string;before:string|null}>=[]
  let errorPageAttempts=0
  const demo=(state:string,reason:string)=>({id:'1',connectionId:'1'.repeat(32),timeMs:1765800000000,state,reason})
  await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
  await page.route(url=>url.pathname==='/api/v1/logs',async route=>{
    const url=new URL(route.request().url())
    const state=url.searchParams.get('state')??''
    const before=url.searchParams.get('before')
    requests.push({state,before})
    if(before==='all-old') {
      await cursorWait.open
      await route.fulfill({json:{data:{items:[demo('disabled','server_shutdown')],nextBefore:'gone'}}}).catch(()=>{})
      return
    }
    if(before==='error-old' && ++errorPageAttempts===1) {
      await route.fulfill({status:503,json:{error:{message:'合成旧页失败'}}})
      return
    }
    await route.fulfill({json:{data:{
      items:[state==='error'?demo('error',before?'sync_failed':'read_error'):demo('connected','sample_ok')],
      nextBefore:before?null:state==='error'?'error-old':'all-old',
    }}})
  })
  await page.goto(rt.baseURL+'/#/settings/status')
  const table=page.getByRole('table',{name:'连接状态事件记录'})
  const filter=page.getByLabel('按连接状态筛选')
  const older=page.getByRole('button',{name:'较早事件',exact:true})
  const newer=page.getByRole('button',{name:'较新事件',exact:true})
  await expect(table).toContainText('采样正常')
  try {
    await older.click()
    await expect.poll(()=>requests.some(q=>q.before==='all-old')).toBe(true)
    await filter.selectOption('error')
    await expect(table).toContainText('读取错误')
    await expect(table).not.toContainText('采样正常')
    await expect(newer).toBeDisabled()
  } finally { cursorWait.release() }
  await older.click()
  const failure=page.getByRole('alert').filter({hasText:'合成旧页失败'})
  await expect(failure).toContainText('第 2 页失败')
  await expect(failure).toContainText('上次成功读取的第 1 页')
  await expect(table).toContainText('读取错误')
  await expect(table).not.toContainText('服务关闭')
  await expect(older).toBeDisabled()
  await failure.getByRole('button',{name:'重试连接事件'}).click()
  await expect(table).toContainText('同步失败')
  await expect(newer).toBeEnabled()
  expect(requests).toEqual([
    {state:'',before:null},{state:'',before:'all-old'},{state:'error',before:null},
    {state:'error',before:'error-old'},{state:'error',before:'error-old'},
  ])
})

test('设备切页失败标出旧页，重试精确页；快速切标签不会恢复旧点位或多出维护入口', async ({page}) => {
  const rt=loadRuntime()
  const waiting=gate()
  const requests:Array<{label:string;page:number}>=[]
  let secondPageAttempts=0
  let waitForA=false
  const a='合成泵组 A', b='合成泵组 B'
  const fixture=(label:string,count:number)=>({label,count,connectionCount:1,lastUpdatedMs:1765800000000})
  const point=(code:string)=>({id:code,code,name:code+' 名称',connectionId:'1'.repeat(32),type:'int32',unit:'',enabled:true})
  await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
  await page.route('**/api/v1/points/device-labels?**',route=>route.fulfill({json:{data:{items:[fixture(a,51),fixture(b,1)],total:2,page:1,pageSize:50}}}))
  await page.route(url=>url.pathname==='/api/v1/points'&&url.searchParams.has('deviceLabel'),async route=>{
    const url=new URL(route.request().url())
    const label=url.searchParams.get('deviceLabel')??''
    const number=Number(url.searchParams.get('page'))
    requests.push({label,page:number})
    if(label===a && number===2 && ++secondPageAttempts===1) {
      await route.fulfill({status:503,json:{error:{message:'合成设备页失败'}}})
      return
    }
    if(label===a && waitForA) await waiting.open
    const item=point(label===a?'DEMO.A.'+number:'DEMO.B.1')
    await route.fulfill({json:{data:{items:[item],total:label===a?51:1,page:number,pageSize:50}}}).catch(()=>{})
  })
  await page.goto(rt.baseURL+'/#/devices')
  const tree=page.getByRole('complementary',{name:'设备列表'})
  await tree.getByRole('button',{name:new RegExp(a)}).click()
  const table=page.getByRole('table',{name:'所选设备的测点'})
  await expect(table).toContainText('DEMO.A.1')
  const next=page.getByRole('button',{name:'下一页测点',exact:true})
  await next.click()
  const failure=page.getByRole('alert').filter({hasText:'合成设备页失败'})
  await expect(failure).toContainText('第 2 页测点读取失败')
  await expect(failure).toContainText('当前仍显示第 1 页')
  await expect(table).toContainText('DEMO.A.1')
  await expect(next).toBeDisabled()
  await failure.getByRole('button',{name:'重试',exact:true}).click()
  await expect(table).toContainText('DEMO.A.2')
  await expect(table).not.toContainText('DEMO.A.1')
  waitForA=true
  try {
    await page.getByRole('button',{name:'刷新测点',exact:true}).click()
    await expect.poll(()=>requests.filter(q=>q.label===a&&q.page===2).length).toBe(3)
    await tree.getByRole('button',{name:new RegExp(b)}).click()
    await expect(table).toContainText('DEMO.B.1')
    await expect(table).not.toContainText('DEMO.A.2')
  } finally { waiting.release() }
  await expect(page.getByRole('heading',{name:b,exact:true})).toBeVisible()
  await expect(page.getByRole('link',{name:'在测点管理中维护标签',exact:true})).toHaveCount(1)
  await expect(page.getByRole('link',{name:'在测点管理中维护标签',exact:true})).toHaveAttribute('href',/#\/points$/)
  expect(requests.at(-1)).toEqual({label:b,page:1})
})
