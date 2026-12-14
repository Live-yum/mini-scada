import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('独立编辑器静态预览区分草稿与发布快照，不中断当前编辑',async ({page})=>{
 const runtime=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
   const response=await fetch(runtime.baseURL+'/api/v1'+path,{method,headers:{Origin:runtime.baseURL,Cookie:'session='+runtime.session,
    ...(body===undefined?{}:{'X-CSRF-Token':runtime.csrf,'Content-Type':'application/json'})},body:body===undefined?undefined:JSON.stringify(body)})
   const json=await response.json()
   expect(response.ok,`${method} ${path}: ${JSON.stringify(json)}`).toBe(true)
   return json.data
 }
 const s=await api('/screens','POST',{name:'草稿快照预览验收',slug:'editor-preview-dialog-case',mode:'editable'})
 const path='/screens/'+s.id
 const scene=(fill:string)=>({schemaVersion:1,mode:'editable',canvas:{width:320,height:260,background:'#fff'},layers:[{id:'main'}],assets:[],
  objects:[{id:'legend',layerId:'main',type:'rect',z:0,transform:[1,0,0,1,10,10],geometry:{width:100,height:100},style:{fill},bindings:[],actions:[]}]})
 await api(path+'/draft','PUT',{expectedVersion:s.version,scene:scene('#123456')})
 await api(path+'/publish','POST',{expectedVersion:s.version+1,confirmWarnings:true})
 await api(path+'/draft','PUT',{expectedVersion:s.version+2,scene:scene('#5a220f')})
 await page.context().addCookies([{name:'session',value:runtime.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(runtime.baseURL+'/#'+path+'/edit')
 const draft=page.getByRole('button',{name:'预览草稿',exact:true})
 await expect(draft).toBeEnabled()
 const canvas=page.locator('.editor-center canvas').first()
 await expect(canvas).toBeVisible()
 await canvas.evaluate(el=>{(window as any).__editorPreviewBaseline=el})
 await draft.click()
 const dialog=page.getByRole('dialog',{name:'画面预览'})
 await expect(dialog).toBeVisible()
 await expect(dialog.locator('[data-preview-source]')).toContainText('已保存草稿')
 await expect(dialog.locator('[data-preview-source]')).toContainText('无实时数据')
 const preview=dialog.locator('canvas').first()
 const pixel=()=>preview.evaluate((c:HTMLCanvasElement)=>[...c.getContext('2d')!.getImageData(20,20,1,1).data])
 await expect.poll(pixel).toEqual([90,34,15,255])
 await dialog.getByRole('button',{name:'已发布',exact:true}).click()
 await expect(dialog.locator('[data-preview-source]')).toContainText('已发布快照')
 await expect(dialog.getByRole('button',{name:'已发布',exact:true})).toHaveAttribute('aria-pressed','true')
 await expect.poll(pixel).toEqual([18,52,86,255])
 await page.keyboard.press('Escape')
 await expect(dialog).toHaveCount(0)
 expect(await canvas.evaluate(el=>el===(window as any).__editorPreviewBaseline)).toBe(true)
 const publishedButton=page.getByRole('button',{name:'预览发布快照',exact:true})
 await publishedButton.click()
 await expect.poll(pixel).toEqual([18,52,86,255])
 await dialog.getByRole('button',{name:'关闭画面预览'}).click()
 await expect(dialog).toHaveCount(0)
})

test('编辑器按图纸目录筛选并通过缩略图切换画面',async ({page})=>{
 const runtime=loadRuntime()
 const api=async(path:string,method:string,body:unknown)=>{
  const r=await fetch(runtime.baseURL+'/api/v1'+path,{method,headers:{Origin:runtime.baseURL,Cookie:'session='+runtime.session,
     'X-CSRF-Token':runtime.csrf,'Content-Type':'application/json'},body:JSON.stringify(body)})
  const json=await r.json()
  expect(r.ok,JSON.stringify(json)).toBe(true)
  return json.data
 }
 const folder=await api('/screens/folders','POST',{name:'测试工艺区',parentId:''})
 const child=await api('/screens/folders','POST',{name:'仪表子目录',parentId:folder.id})
 const first=await api('/screens','POST',{name:'主图纸',slug:'blueprints-parent-a',folderId:folder.id,mode:'editable'})
 const second=await api('/screens','POST',{name:'仪表图纸',slug:'blueprints-child-b',folderId:child.id,mode:'editable'})
 for(let i=0;i<10;i++) await api('/screens','POST',{name:`同目录图纸${i}`,slug:`blueprints-parent-extra-${i}`,folderId:folder.id,mode:'editable'})
 await api('/screens/'+second.id+'/draft','PUT',{expectedVersion:second.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:320,height:200},layers:[{id:'main'}],objects:[],assets:[]}})
 await page.context().addCookies([{name:'session',value:runtime.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(runtime.baseURL+'/#/screens/'+first.id+'/edit')
 const resources=page.getByRole('complementary',{name:'资源面板'})
 const directory=resources.getByRole('group',{name:'图纸目录'})
 const gallery=resources.getByRole('group',{name:'画面缩略图'})
 await expect(directory.getByRole('button',{name:'测试工艺区',exact:true})).toHaveAttribute('aria-pressed','true')
 await expect(gallery.getByRole('button',{name:'打开画面：主图纸'})).toBeVisible()
 await expect(gallery.getByRole('button',{name:'打开画面：同目录图纸9'})).toBeVisible()
 await expect(gallery.getByRole('button',{name:'打开画面：仪表图纸'})).toHaveCount(0)
 await expect(gallery.getByRole('button',{name:'进入目录：仪表子目录'})).toBeVisible()
 const slider=resources.getByRole('slider',{name:'缩略图大小'})
 await slider.press('End')
 await expect(slider).toHaveValue('112')
 const other=gallery.getByRole('button',{name:'打开画面：同目录图纸9',exact:true})
 await other.scrollIntoViewIfNeeded()
 const geometry=()=>other.evaluate(b=>{
  const grid=b.parentElement!
  const box=(el:Element)=>{const {x,y,width,height}=el.getBoundingClientRect();return [x,y,width,height]}
  return [grid.scrollTop,box(grid),box(b),box(b.firstElementChild!),box(b.lastElementChild!)]
 })
 const before=await geometry()
 await other.click()
 await expect(page.getByRole('tab',{name:'同目录图纸9',exact:true})).toHaveAttribute('aria-selected','true')
 await expect(slider).toHaveValue('112')
 await expect.poll(geometry).toEqual(before)
 await expect(other.getByRole('img',{name:'当前画面缩略图'})).toHaveAttribute('preserveAspectRatio','xMidYMid meet')
 await directory.getByRole('button',{name:'展开测试工艺区'}).click()
 await expect(directory.getByRole('button',{name:'仪表子目录',exact:true})).toBeVisible()
 await directory.getByRole('button',{name:'收起测试工艺区'}).click()
 await expect(directory.getByRole('button',{name:'仪表子目录',exact:true})).toHaveCount(0)
 await gallery.getByRole('button',{name:'进入目录：仪表子目录'}).dblclick()
 await expect(directory.getByRole('button',{name:'仪表子目录',exact:true})).toHaveAttribute('aria-pressed','true')
 await expect(gallery.getByRole('button',{name:'打开画面：主图纸'})).toHaveCount(0)
 const thumbnail=resources.getByRole('group',{name:'画面缩略图'}).getByRole('button',{name:'打开画面：仪表图纸'})
 await expect(thumbnail).toBeVisible()
 await thumbnail.click()
 await expect(page.getByRole('tablist',{name:'已打开画面'}).getByRole('tab',{name:'仪表图纸'})).toHaveAttribute('aria-selected','true')
 await expect(slider).toHaveValue('112')
})
