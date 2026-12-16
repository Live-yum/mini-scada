import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('图层对象树支持键盘折叠、搜索路径与选择联动', async ({ page }) => {
  const rt = loadRuntime()
  async function api(path: string, method: string, body: unknown) {
    const response = await fetch(rt.baseURL + '/api/v1' + path, {
      method, headers: {
        Cookie: 'session=' + rt.session, Origin: rt.baseURL,
        'Content-Type': 'application/json', 'X-CSRF-Token': rt.csrf,
      }, body: JSON.stringify(body),
    })
    expect(response.ok, method + ' ' + path + ': ' + response.status).toBe(true)
    const json = await response.json()
    return json.data ?? json
  }

  const created = await api('/screens', 'POST', {
    name: '图层对象树', slug: 'editor-layer-tree-' + Date.now().toString(36), mode: 'editable',
  })
  const route = '/screens/' + created.id
  const group = (id: string, name: string, z: number, parentId?: string) => ({
    id, name, type: 'group', layerId: 'main', z, parentId, transform: [1,0,0,1,0,0],
    geometry: { width: 0, height: 0 }, style: {}, bindings: [], actions: [],
  })
  await api(route + '/draft', 'PUT', { expectedVersion: created.version, scene: {
    schemaVersion: 1, mode: 'editable', canvas: { width: 640, height: 480 },
    layers: [{ id: 'main' }], assets: [],
    objects: [
      group('outer-pump', '父组合', 0),
      { id: 'unrelated', type: 'rect', layerId: 'main', z: 1, transform: [1,0,0,1,250,100],
        geometry: { width: 60, height: 40 }, style: { fill: '#0077bb' }, bindings: [], actions: [] },
      group('inner-pump', '子组合', 2, 'outer-pump'),
      { id: 'pump-leaf', type: 'text', layerId: 'main', parentId: 'inner-pump', z: 3, transform: [1,0,0,1,10,40],
        geometry: { width: 100, height: 30, text: '唯一的子图元文字' }, style: { fill: '#0077bb', fontSize: 18 }, bindings: [], actions: [] },
    ],
  } })

  await page.context().addCookies([{ name: 'session', value: rt.session, domain: '127.0.0.1', path: '/' }])
  await page.goto(rt.baseURL + '/#' + route + '/edit')
  const panes = page.getByRole('tablist', { name: '列表、图层与鹰眼' })
  const layers = panes.getByRole('tab', { name: '图层' })
  const list = panes.getByRole('tab', { name: '列表' })
  const row = (id: string) => page.locator('.object-row[data-object-id="' + id + '"]')
  const filter = page.getByRole('searchbox', { name: '查找图元' })
  await layers.click()
  await expect(page.locator('.layer-objects .object-row')).toHaveCount(0)
  await page.getByRole('button',{name:/^展开图层 /}).click()
  await expect(page.locator('.layer-objects .object-row')).toHaveCount(4)
  await expect(row('unrelated')).toHaveAccessibleName(/矩形 1/)
  await expect(row('unrelated')).not.toContainText('unrelated')
  await expect(row('pump-leaf')).toHaveAccessibleName(/唯一的子图元文字.*子图元/)
  await expect(row('pump-leaf')).not.toContainText('pump-leaf')
  expect(await page.locator('.layer-objects .object-row').evaluateAll(nodes => nodes.map(node => node.getAttribute('data-object-id'))))
    .toEqual(['outer-pump', 'inner-pump', 'pump-leaf', 'unrelated'])

  const outer = page.getByRole('button', { name: /^(折叠|展开)组合 父组合$/ })
  await outer.focus()
  await page.keyboard.press('ArrowLeft')
  await expect(outer).toHaveAttribute('aria-expanded', 'false')
  await expect(outer).toBeFocused()
  await expect(row('pump-leaf')).toHaveCount(0)
  await page.keyboard.press('ArrowRight')
  await expect(outer).toHaveAttribute('aria-expanded', 'true')
  await expect(row('pump-leaf')).toBeVisible()
  await page.keyboard.press('Space')
  await expect(outer).toHaveAttribute('aria-expanded', 'false')

  await filter.fill('唯一的子图元文字')
  await expect(row('unrelated')).toHaveCount(0)
  await expect(outer).toBeDisabled()
  await expect(row('pump-leaf')).toBeVisible()
  await filter.clear()
  await expect(row('pump-leaf')).toHaveCount(0)

  await list.click()
  await row('pump-leaf').click()
  await expect(row('pump-leaf')).toHaveAttribute('aria-pressed', 'true')
  await layers.click()
  await expect(row('pump-leaf')).toHaveAttribute('aria-pressed', 'true')
  await expect(outer).toHaveAttribute('aria-expanded', 'true')
  await expect(page.locator('.layer-head.linked')).toHaveCount(1)
})

test('画布选中不会清空树的搜索，定位所选才恢复筛选和滚动',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const res=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(body===undefined?{}:{'X-CSRF-Token':rt.csrf,'Content-Type':'application/json'})},
   body:body===undefined?undefined:JSON.stringify(body)})
  const result=await res.json();expect(res.ok,JSON.stringify(result)).toBe(true);return result.data
 }
 const s=await api('/screens','POST',{name:'对象定位回归',slug:'tree-locate-'+Date.now().toString(36),mode:'editable'})
 const screen='/screens/'+s.id
 const shape=(id:string,x:number,y:number,z:number)=>({id,type:'rect',layerId:'main',z,transform:[1,0,0,1,x,y],
  geometry:{width:30,height:25},style:{fill:'#2169ad'},bindings:[],actions:[]})
 await api(screen+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:580,height:430},
  layers:[{id:'main'}],assets:[],objects:[shape('find-me',35,25,0),...Array.from({length:510},(_,i)=>shape('tile-'+i,12+i%20*28,100+Math.floor(i/20)*9,i+1)),shape('selected-last',300,36,520)]}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+screen+'/edit')
 const row=(id:string)=>page.locator('.object-row[data-object-id="'+id+'"]')
 const search=page.getByRole('searchbox',{name:'查找图元',exact:true})
 await page.getByRole('tab',{name:'图层',exact:true}).click()
 await search.fill('find-me')
 await expect(row('find-me')).toBeVisible()
 const box=(await page.locator('.canvas-sizer').boundingBox())!
 await page.mouse.click(box.x+315*box.width/580,box.y+48*box.height/430)
 await expect(page.locator('[data-editor-key="selected-last:x"]')).toHaveValue('300')
 await expect(search).toHaveValue('find-me')
 await expect(row('selected-last')).toHaveCount(0)
 await page.getByRole('button',{name:'定位所选',exact:true}).click()
 await expect(search).toHaveValue('find-me')
 await expect(row('selected-last')).toHaveAttribute('aria-pressed','true')
 expect(await page.locator('.object-row').count()).toBeLessThan(90)
 await expect(row('selected-last')).toBeInViewport()
 await page.getByRole('button',{name:'返回筛选',exact:true}).click()
 await expect(row('selected-last')).toHaveCount(0)
 await expect(row('find-me')).toBeVisible()
})
