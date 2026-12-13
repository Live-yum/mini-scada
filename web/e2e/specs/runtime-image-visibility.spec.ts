import { createHash } from 'node:crypto'
import { expect, test, type WebSocketRoute } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('visibility deltas reuse the published image and the existing canvas', async ({ page }) => {
  const runtime = loadRuntime()
  const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAQAAAAECAIAAAAmkwkpAAAAFElEQVR4nGPkORbIAANMDEgANwcAOZUBK/PZrRsAAAAASUVORK5CYII=', 'base64')
  const hash = createHash('sha256').update(png).digest('hex')
  const version = 'a'.repeat(32), pointId = 'b'.repeat(32)
  const scene = {schemaVersion:1,mode:'editable',canvas:{width:150,height:100,background:'#ffffff',fit:'none',align:'top-left',overflow:'auto'},
    assets:[{sha256:hash}],layers:[{id:'main'}],objects:[{
      id:'image',type:'image',layerId:'main',transform:[1,0,0,1,10,10],geometry:{width:60,height:60,assetHash:hash},style:{},
      bindings:[{property:'visible',op:'bool',pointIds:[pointId],params:{},badPolicy:'placeholder'}],actions:[],
    }]}
  const sample = (value: boolean) => ({pointId, value, quality:'good', type:'bool', receivedTime:new Date().toISOString()})
  const runtimePattern = '**/api/v1/runtime/' + runtime.slug
  let requests = 0
  await page.context().addCookies([{name:'session',value:runtime.session,domain:'127.0.0.1',path:'/'}])
  await page.route(runtimePattern + '/scene', route => route.fulfill({json:{data:scene},headers:{'X-Scene-Version':version}}))
  await page.route(runtimePattern + '/values?*', route => route.fulfill({json:{data:{versionId:version,items:[sample(true)]}}}))
  await page.route(runtimePattern + '/assets/' + hash + '?*', route => {
    requests += 1
    return route.fulfill({contentType:'image/png',body:png})
  })
  let stream: WebSocketRoute | undefined
  await page.routeWebSocket(runtimePattern + '/stream?*', ws => {
    stream = ws
    ws.onMessage(() => {})
    ws.send(JSON.stringify({op:'snapshot',streamId:'local-image-test',version,seq:1,watermark:Date.now(),samples:[sample(true)]}))
  })
  await page.goto(runtime.viewURL.split('#')[0])
  const canvas = page.getByRole('img', {name:'组态画面'}).locator('canvas').first()
  await expect(canvas).toBeVisible()
  const pixel = () => canvas.evaluate((c: HTMLCanvasElement) => Array.from(c.getContext('2d')!.getImageData(30,30,1,1).data))
  // 时序加固：图片管线（fetch+SHA-256+解码）预算 15s，poll 显式 20s 高于该预算；
  // 像素期望值不变（只断言渲染结果，不放宽内容）。
  await expect.poll(pixel, { timeout: 20_000 }).toEqual([12,198,81,255])
  await expect.poll(() => Boolean(stream), { timeout: 20_000 }).toBe(true)
  const firstCanvas = await canvas.elementHandle()
  stream!.send(JSON.stringify({op:'delta',seq:2,watermark:Date.now(),samples:[sample(false)]}))
  await expect.poll(pixel, { timeout: 20_000 }).toEqual([0,0,0,0])
  stream!.send(JSON.stringify({op:'delta',seq:3,watermark:Date.now(),samples:[sample(true)]}))
  await expect.poll(pixel, { timeout: 20_000 }).toEqual([12,198,81,255])
  expect(await canvas.evaluate((c,original) => c === original, firstCanvas)).toBe(true)
  expect(requests).toBe(1)
})

test('a runtime without browser integrity support explains the placeholder and skips the image request',async({page})=>{
  const runtime=loadRuntime(), hash='d'.repeat(64),version='e'.repeat(32)
  const route='**/api/v1/runtime/'+runtime.slug
  await page.context().addCookies([{name:'session',value:runtime.session,domain:'127.0.0.1',path:'/'}])
  await page.addInitScript(()=>Object.defineProperty(globalThis.crypto,'subtle',{configurable:true,value:undefined}))
  await page.route(route+'/scene',r=>r.fulfill({json:{data:{schemaVersion:1,mode:'editable',canvas:{width:150,height:100},layers:[{id:'main'}],assets:[],
    objects:[{id:'fixture-image',type:'image',layerId:'main',transform:[1,0,0,1,12,12],geometry:{width:50,height:50,assetHash:hash},style:{},bindings:[],actions:[]}]}},headers:{'X-Scene-Version':version}}))
  await page.route(route+'/values?*',r=>r.fulfill({json:{data:{versionId:version,items:[]}}}))
  await page.routeWebSocket(route+'/stream?*',ws=>{ws.onMessage(()=>{});ws.send(JSON.stringify({op:'snapshot',streamId:'fixture',seq:1,watermark:0,version,samples:[]}))})
  let requests=0
  await page.route(route+'/assets/'+hash+'?*',r=>{requests++;return r.fulfill({status:404})})
  await page.goto(runtime.viewURL.split('#')[0])
  await expect(page.getByRole('img',{name:'组态画面'}).locator('canvas').first()).toBeVisible()
  await expect(page.locator('.scene-warning')).toHaveText('无法校验图片完整性，已显示占位。请使用本机地址或受信任的 HTTPS。')
  expect(requests).toBe(0)
})
