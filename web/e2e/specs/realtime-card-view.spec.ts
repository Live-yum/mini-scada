import { expect, test, type WebSocketRoute } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('数据监测只呈现同页一套卡片或表格，切换不新增订阅而无效值不会沿用',async({page})=>{
 const rt=loadRuntime()
 const post=async(path:string,body:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method:'POST',headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,'X-CSRF-Token':rt.csrf,'Content-Type':'application/json'},body:JSON.stringify(body)})
  expect(r.ok).toBe(true)
  return (await r.json()).data
 }
 const channel=await post('/connections',{name:'卡片视图合成通道',protocol:'simulator',options:{}})
 const point=await post('/points',{connectionId:channel.id,code:'CARD-QUALITY-SYNTH',name:'卡片压力样本',type:'float64',unit:'kPa',scanMs:1000,historyMode:'off',source:{kind:'constant',value:42.5}})
 const times:number[]=[]
 const subscriptions:string[][]=[]
 let current:WebSocketRoute|undefined
 let streamIndex=0, currentStream=''
 await page.routeWebSocket('**/api/v1/value-stream',socket=>{
  socket.onMessage(text=>{
   const packet=JSON.parse(String(text))
   if(packet.op==='ping'){socket.send(JSON.stringify({op:'pong',requestId:packet.requestId}));return}
   if(packet.op!=='subscribe')return
   subscriptions.push(packet.pointIds)
   current=socket;currentStream='card-stream-'+ ++streamIndex
   socket.send(JSON.stringify({op:'snapshot',seq:1,streamId:currentStream,requestId:packet.requestId,
    samples:packet.pointIds.filter((id:string)=>id===point.id).map((id:string)=>({pointId:id,value:42.5,quality:'good',receivedTime:new Date().toISOString(),source:'simulator'}))}))
  })
 })
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 page.on('request', req=>{
  const path=new URL(req.url()).pathname
  if(path==='/api/v1/points'||path==='/api/v1/values/latest')times.push(Date.now())
 })
 await page.goto(rt.baseURL+'/#/realtime',{waitUntil:'domcontentloaded'})
 const search=page.getByLabel('搜索测点代码、名称或别名')
 await search.fill('CARD-QUALITY-SYNTH')
 await search.press('Enter')
 const tableRow=page.getByRole('row').filter({hasText:'CARD-QUALITY-SYNTH'})
 await expect(tableRow).toContainText('42.5 kPa')
 await expect.poll(()=>subscriptions.at(-1)).toEqual([point.id])
 const columns=page.getByRole('group',{name:'测点列表视图'})
 const table=columns.getByRole('button',{name:'表格',exact:true})
 const cards=columns.getByRole('button',{name:'卡片',exact:true})
 await expect(table).toHaveAttribute('aria-pressed','true')
 const before=[subscriptions.length,times.length]
 for(const width of [1920,1280,390]){
  await page.setViewportSize({width,height:900})
  await cards.click()
  const cardList=page.getByRole('list',{name:'当前页测点卡片'})
  await expect(cardList.getByRole('listitem')).toHaveCount(1)
  await expect(cardList).toContainText('42.5 kPa')
  await expect(tableRow).toHaveCount(0)
  await table.click()
  await expect(cardList).toHaveCount(0)
  await expect(tableRow).toContainText('42.5 kPa')
 }
 expect([subscriptions.length,times.length]).toEqual(before)
 await cards.click()
 const cardList=page.getByRole('list',{name:'当前页测点卡片'})
 current!.send(JSON.stringify({op:'delta',seq:2,streamId:currentStream,samples:[{
  pointId:point.id,value:42.5,quality:'stale',receivedTime:new Date().toISOString(),lastGoodTime:'2025-06-01T00:00:00Z',
 }]}))
 await expect(cardList).toContainText('过期')
 await expect(cardList).not.toContainText('42.5 kPa')
 await expect(cardList).toContainText('最后有效时间')
 await table.click()
 await expect(tableRow).not.toContainText('42.5 kPa')
})
