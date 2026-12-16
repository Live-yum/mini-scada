import { expect,test } from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('简单 SVG 只转换原生可编辑图元，拒绝非白名单外部素材',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const r=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(body===undefined?{}:{'X-CSRF-Token':rt.csrf,'Content-Type':'application/json'})},
   body:body===undefined?undefined:JSON.stringify(body)})
  const json=await r.json()
  expect(r.ok,JSON.stringify(json)).toBe(true)
  return json.data
 }
 const s=await api('/screens','POST',{name:'简单 SVG 验收',slug:'svg-native-'+Date.now().toString(36),mode:'editable'})
 const path='/screens/'+s.id
 await api(path+'/draft','PUT',{expectedVersion:s.version,scene:{schemaVersion:1,mode:'editable',
  canvas:{width:500,height:350},layers:[{id:'main',visible:true,locked:false}],objects:[],assets:[]}})
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 let fetches=0
 await page.route('**/fixture-external-image.png',route=>{fetches++;return route.fulfill({status:404})})
 await page.goto(rt.baseURL+'/#'+path+'/edit')
 await page.getByRole('tab',{name:'资源',exact:true}).click()
 const input=page.getByLabel('选择简单 SVG 图元文件',{exact:true})
 const importSVG=async(text:string)=>input.setInputFiles({name:'fixture.svg',mimeType:'image/svg+xml',buffer:Buffer.from(text)})
 const root='<svg xmlns="http://www.w3.org/2000/svg" viewBox="10 20 140 80">'
 const bad=[
  '<!DOCTYPE svg>'+root+'</svg>',
  root+'<rect x="20" y="30" width="30" height="30"/><image href="/fixture-external-image.png"/></svg>',
  root+'<rect x="20" y="30" width="30" height="30" style="fill:red"/></svg>',
  root+'<rect x="20" y="30" width="30" height="30" fill="url(#local)"/></svg>',
 ]
 for(const markup of bad){
  await importSVG(markup)
  await expect(page.getByRole('alert').filter({hasText:/未导入任何图元/})).toBeVisible()
  await expect(page.locator('.editor-status')).toContainText('图元 0')
  await expect(page.getByRole('button',{name:'导入简单 SVG',exact:true})).toBeEnabled()
 }
 await importSVG(root+'<rect x="20" y="30" width="36" height="24" fill="#567abc"/>'+
   '<circle cx="95" cy="45" r="12" fill="#1e708b"/>'+
   '<polyline points="30,65 40,85 70,85" fill="none" stroke="#13659d"/>'+
   '<polygon points="103,65 118,78 103,90" fill="#888"/></svg>')
 await expect(page.locator('.editor-status')).toContainText('图元 4')
 const button=(name:string)=>page.getByRole('button',{name,exact:true})
 await button('撤销').click()
 await expect(page.locator('.editor-status')).toContainText('图元 0')
 await button('重做').click()
 await expect(page.locator('.editor-status')).toContainText('图元 4')
 await button('保存草稿').click()
 await expect.poll(async()=>(await api(path+'/draft')).scene.objects.length).toBe(4)
 const initial=(await api(path+'/draft')).scene
 expect(initial.objects.map((o:any)=>o.type)).toEqual(['rect','ellipse','polyline','polyline'])
 expect(initial.objects[3].geometry.closed).toBe(true)
 expect(initial.objects[3].style.fill).toBe("#888888")
 expect(initial.assets).toEqual([])
 const id=initial.objects[0].id
 await page.locator('.object-row[data-object-id="'+id+'"]').click()
 const width=page.locator('[data-editor-key="'+id+':width"]')
 await width.fill('42')
 await width.blur()
 await button('保存草稿').click()
 await expect.poll(async()=>(await api(path+'/draft')).scene.objects[0].geometry.width).toBe(42)
 await api(path+'/publish','POST',{expectedVersion:(await api(path)).version,confirmWarnings:true})
 await page.goto(rt.baseURL+'/view/'+s.slug)
 await expect(page.getByRole('img',{name:'组态画面'}).locator('canvas')).toBeVisible()
 expect(fetches).toBe(0)
})
