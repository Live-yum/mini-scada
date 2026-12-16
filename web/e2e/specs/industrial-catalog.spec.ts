import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('组件目录可搜索、插入、编辑并持久化工业图元', async ({ page }) => {
  const runtime = loadRuntime()
  const base = runtime.baseURL
  const api = async (path: string, method = 'GET', body?: unknown) => {
    const response = await fetch(base + '/api/v1' + path, {
      method, headers: {
        Cookie: `session=${runtime.session}`, Origin: base,
        ...(body === undefined ? {} : { 'Content-Type': 'application/json', 'X-CSRF-Token': runtime.csrf }),
      }, body: body === undefined ? undefined : JSON.stringify(body),
    })
    const payload = await response.json()
    expect(response.ok, `${method} ${path}: ${response.status}`).toBeTruthy()
    return payload.data ?? payload
  }
  const created = await api('/screens', 'POST', { name: '工业组件验收', slug: 'industrial-catalog-regression', mode: 'editable' })
  const root = `/screens/${created.id}`
  await api(root + '/draft', 'PUT', { expectedVersion: created.version, scene: {
    schemaVersion: 1, mode: 'editable', canvas: {width: 800, height: 600},
    layers: [{id: 'locked', locked: true}, {id: 'main'}], assets: [], objects: [],
  } })
  await page.context().addCookies([{ name: 'session', value: runtime.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(base + '/#' + root + '/edit')
  await expect(page.locator('.scene-editor')).toBeVisible()
  await page.getByRole('tab', { name: '组件', exact: true }).click()
  const categories = page.getByRole('navigation', { name: '组件目录' })
  const equipment = categories.getByRole('button', { name: '设备与容器', exact:true })
  await equipment.click()
  await expect(equipment).toHaveAttribute('aria-pressed','true')
  const tank = page.locator('[data-catalog-key="tank"]')
  await expect(tank).toBeVisible()
  const liquid = tank.locator('canvas.catalog-drawing')
  await expect(liquid).toBeVisible()
  // Validate the tank's actual water fill, not just a mounted path.
  await expect.poll(() => liquid.evaluate((canvas:HTMLCanvasElement) => {
    const pixels = canvas.getContext('2d')!.getImageData(0,0,canvas.width,canvas.height).data
    let count=0
    for(let i=0; i<pixels.length; i+=4)
      if(pixels[i]===118 && pixels[i+1]===193 && pixels[i+2]===233 && pixels[i+3]===255)count++
    return count
  })).toBeGreaterThan(3)
  await expect(page.locator('[data-catalog-key="gauge"]')).toHaveCount(0)
  await tank.click()
  await page.locator('.placement-overlay').click()

  await page.getByRole('searchbox', { name: '搜索左侧资源' }).fill('压力表')
  await expect(page.getByRole('status').filter({hasText:'搜索结果 1 项'})).toBeVisible()
  await expect(equipment).toHaveAttribute('aria-pressed','false')
  const gauge = page.locator('[data-catalog-key="gauge"]')
  await expect(gauge).toBeVisible()
  await expect(tank).toHaveCount(0)
  await expect.poll(() => gauge.locator('canvas.catalog-drawing').evaluate((canvas:HTMLCanvasElement) => {
    const pixels=canvas.getContext('2d')!.getImageData(0,0,canvas.width,canvas.height).data
    for(let i=0;i<pixels.length;i+=4)if(pixels[i]>150&&pixels[i]-pixels[i+1]>50&&pixels[i+3]>150)return true
    return false
  })).toBe(true)
  await gauge.click()
  await page.locator('.placement-overlay').click()
  await page.getByRole('button', { name: '保存草稿', exact: true }).click()
  await expect.poll(async () => (await api(root + '/draft')).scene.objects.length).toBe(15)
  const saved = (await api(root + '/draft')).scene
  expect(saved.assets).toEqual([])
  expect(saved.objects.every((object: any) => object.layerId === 'main')).toBeTruthy()
  expect(saved.objects.some((object: any) => object.type === 'polyline' && Array.isArray(object.geometry.points))).toBeTruthy()
  const label = saved.objects.find((object: any) => object.geometry.text === 'T-101')
  expect(label).toBeTruthy()

  await page.getByRole('tab', {name: '列表', exact: true}).click()
  await page.locator('.object-row[data-object-id='+JSON.stringify(label.id)+']').first().click()
  const field = page.locator(`input[data-editor-key="${label.id}:text"]`)
  await expect(field).toBeVisible()
  await field.fill('T-204')
  await field.blur()
  await page.getByRole('button', { name: '保存草稿', exact: true }).click()
  await expect.poll(async () => (await api(root + '/draft')).scene.objects.find((object: any) => object.id === label.id)?.geometry?.text).toBe('T-204')
})

test('资源搜索过滤已引用的图片，不修改草稿', async ({page})=>{
 const rt=loadRuntime()
 const headers={Origin:rt.baseURL,Cookie:'session='+rt.session,'X-CSRF-Token':rt.csrf}
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{...headers,...(body===undefined?{}:{'Content-Type':'application/json'})},body:body===undefined?undefined:JSON.stringify(body)})
  const payload=await r.json()
  expect(r.ok,JSON.stringify(payload)).toBe(true)
  return payload.data
 }
 const s=await api('/screens','POST',{name:'资源搜索验收',slug:'resource-search-'+Date.now().toString(36),mode:'editable'})
 const root='/screens/'+s.id
 const png=Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAQAAAAECAIAAAAmkwkpAAAAFElEQVR4nGPkORbIAANMDEgANwcAOZUBK/PZrRsAAAAASUVORK5CYII=','base64')
 const form=new FormData()
 form.set('file',new Blob([png],{type:'image/png'}),'fixture.png')
 const upload=await fetch(rt.baseURL+'/api/v1'+root+'/assets',{method:'POST',body:form,headers:headers})
 expect(upload.ok).toBe(true)
 const {data:image}=await upload.json()
 const scene={schemaVersion:1,mode:'editable',canvas:{width:500,height:350},layers:[{id:'main'}],
  assets:[{hash:image.hash,mime:image.mime,kind:'image'}],objects:[{id:'fixture-img',type:'image',layerId:'main',
   transform:[1,0,0,1,20,20],geometry:{width:40,height:40,assetHash:image.hash},style:{},bindings:[],actions:[]}]}
 await api(root+'/draft','PUT',{expectedVersion:s.version,scene})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+root+'/edit')
 await page.getByRole('tab',{name:'资源',exact:true}).click()
 const picture=page.getByRole('img',{name:'画面图片资源缩略图',exact:true})
 await expect(picture).toBeVisible()
 const search=page.getByRole('searchbox',{name:'搜索左侧资源'})
 await search.fill('image/jpeg')
 await expect(picture).toHaveCount(0)
 await expect(page.getByText('没有匹配的图片资源。',{exact:true})).toBeVisible()
 await search.fill(image.hash.slice(0,12).toUpperCase())
 await expect(picture).toBeVisible()
 await search.fill('image/png')
 await expect(picture).toBeVisible()
 expect((await api(root+'/draft')).scene.assets).toEqual(scene.assets)
})

test('暖通和配电六种符号可编辑、保存重开并发布为只读画面',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(body===undefined?{}:{'X-CSRF-Token':rt.csrf,'Content-Type':'application/json'})},body:body===undefined?undefined:JSON.stringify(body)})
  const result=await r.json();expect(r.ok,JSON.stringify(result)).toBe(true);return result.data
 }
 const slug='native-industrial-'+Date.now().toString(36)
 const s=await api('/screens','POST',{name:'暖通及配电回归',slug,mode:'editable'})
 const root='/screens/'+s.id
 await api(root+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',
  canvas:{width:770,height:560},layers:[{id:'main'}],assets:[],objects:[]}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+root+'/edit')
 await page.getByRole('tab',{name:'组件',exact:true}).click()
 const nav=page.getByRole('navigation',{name:'组件目录'})
 const groups=[
  ['暖通设备',['fan','damper','cooling-tower'],['FAN-101','DMP-101','CT-101']],
  ['配电设备',['switchgear','transformer','circuit-breaker'],['SG-101','TR-101','CB-101']],
 ] as const
 for(const [name,keys] of groups){
  await nav.getByRole('button',{name,exact:true}).click()
  for(const key of keys){
   const card=page.locator('[data-catalog-key="'+key+'"]')
   const preview=card.locator('canvas.catalog-drawing')
   await expect(preview).toBeVisible()
   await expect.poll(()=>preview.evaluate((canvas:HTMLCanvasElement)=>{
    const {width,height}=canvas
    const pixels=canvas.getContext('2d')!.getImageData(0,0,width,height).data
    let ink=0
    for(let i=3;i<pixels.length;i+=4)if(pixels[i]>0)ink++
    return ink
   })).toBeGreaterThan(20)
   await card.click()
   await page.locator('.placement-overlay').click()
  }
 }
 const save=page.getByRole('button',{name:'保存草稿',exact:true})
 await save.click()
 const tags=groups.flatMap(g=>[...g[2]])
 await expect.poll(async()=>(await api(root+'/draft')).scene.objects.filter((o:any)=>tags.includes(o.geometry.text)).length).toBe(6)
 const before=(await api(root+'/draft')).scene
 expect(before.objects.every((o:any)=>o.actions.length===0&&o.bindings.length===0)).toBe(true)
 expect(before.assets).toEqual([])
 const label=before.objects.find((o:any)=>o.geometry.text==='FAN-101')
 await page.locator('.object-row[data-object-id="'+label.id+'"]').click()
 const field=page.locator('[data-editor-key="'+label.id+':text"]')
 await field.fill('FAN-204')
 await field.blur()
 await save.click()
 await expect.poll(async()=>(await api(root+'/draft')).scene.objects.find((o:any)=>o.id===label.id)?.geometry.text).toBe('FAN-204')
 await page.reload()
 await page.locator('.object-row[data-object-id="'+label.id+'"]').click()
 await expect(field).toHaveValue('FAN-204')
 await api(root+'/publish','POST',{expectedVersion:(await api(root)).version,confirmWarnings:true})
 await page.goto(rt.baseURL+'/view/'+slug)
 await expect(page.getByRole('img',{name:'组态画面'}).locator('canvas')).toBeVisible()
})
