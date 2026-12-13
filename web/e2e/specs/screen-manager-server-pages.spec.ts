import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('项目 210+ 张画面按页读取，搜索、子目录与发布状态由服务端求交集', async ({ page }) => {
 test.setTimeout(120_000)
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const response=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const result=await response.json()
  expect(response.ok,JSON.stringify(result)).toBe(true)
  return result.data
 }
 const seed=Date.now().toString(36)
 const create=(name:string,slug:string,folderId='')=>api('/screens','POST',{name,slug,folderId,mode:'editable'})
 const indices=Array.from({length:210},(_,i)=>i)
 for(let i=0;i<indices.length;i+=10){
  await Promise.all(indices.slice(i,i+10).map(n=>create('批量图纸 '+String(n).padStart(3,'0'),'paged-'+seed+'-'+n)))
 }
 const folder=await api('/screens/folders','POST',{name:'分页父目录',parentId:''})
 const child=await api('/screens/folders','POST',{name:'分页子目录',parentId:folder.id})
 const live=await create('嵌套同类 已发布','paged-live-'+seed,child.id)
 await create('嵌套同类 未发布','paged-draft-'+seed,child.id)
 await api('/screens/'+live.id+'/draft','PUT',{expectedVersion:live.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:320,height:180},layers:[{id:'main'}],assets:[],objects:[]}})
 await api('/screens/'+live.id+'/publish','POST',{expectedVersion:live.version+1})
 const queries: URLSearchParams[]=[]
 page.on('request',request=>{
  const url=new URL(request.url())
  if(request.method()==='GET'&&url.pathname==='/api/v1/screens')queries.push(url.searchParams)
 })
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#/screens')
 const search=page.getByRole('searchbox',{name:'搜索画面名称或标识'})
 await search.fill('批量图纸')
 await expect(page.locator('.card-title').getByText('批量图纸 000',{exact:true})).toBeVisible()
 await expect(page.locator('.card-title')).toHaveCount(10)
 const pager=page.getByRole('navigation',{name:'画面分页'})
 await expect(pager).toContainText('210')
 await pager.getByRole('button',{name:'下一页'}).click()
 await expect(page.locator('.card-title').getByText('批量图纸 010',{exact:true})).toBeVisible()
 await expect(page.locator('.card-title').getByText('批量图纸 000',{exact:true})).toHaveCount(0)
 expect(queries.some(query=>query.get('page')==='2'&&query.get('pageSize')==='10')).toBe(true)
 let slowArrived=false
 let releaseSlow!:()=>void
 const slow=new Promise<void>(resolve=>{releaseSlow=resolve})
 await page.route(url=>url.pathname==='/api/v1/screens'&&url.searchParams.get('search')==='批量图纸 009',async route=>{
  slowArrived=true
  await slow
  await route.continue().catch(()=>{}) // Superseded by the AbortController.
 })
 try{
  await search.fill('批量图纸 009')
  await expect.poll(()=>slowArrived).toBe(true)
  await search.fill('批量图纸 205')
  await expect(page.locator('.card-title').getByText('批量图纸 205',{exact:true})).toBeVisible()
 }finally{releaseSlow()}
 await expect(page.locator('.card-title')).toHaveCount(1)
 await expect(page.locator('.card-title').getByText('批量图纸 009',{exact:true})).toHaveCount(0)
 const directory=page.getByRole('complementary',{name:'画面目录'})
 await directory.getByRole('button',{name:'分页父目录',exact:true}).click()
 await search.fill('嵌套同类')
 const publication=page.getByRole('combobox',{name:'发布状态',exact:true})
 await publication.selectOption('published')
 await expect(page.locator('.card-title')).toHaveCount(1)
 await expect(page.locator('.card-title').getByText('嵌套同类 已发布',{exact:true})).toBeVisible()
 expect(queries.some(query=>query.get('publication')==='published'&&query.get('folderId')===folder.id&&query.get('search')==='嵌套同类')).toBe(true)
 await publication.selectOption('draft')
 await expect(page.locator('.card-title').getByText('嵌套同类 未发布',{exact:true})).toBeVisible()
 expect(queries.every(query=>query.get('pageSize')==='10')).toBe(true)
 await page.getByRole('button',{name:'打开编辑器',exact:true}).click()
 const picker=page.getByRole('dialog',{name:'打开编辑器'})
 await expect(picker.getByRole('combobox',{name:'选择图纸'})).toHaveValue((await api('/screens?publication=draft&search='+encodeURIComponent('嵌套同类'))).items[0].id)
 await picker.getByRole('button',{name:'打开',exact:true}).click()
 await expect(page.locator('.editor-center canvas').first()).toBeVisible()
})
