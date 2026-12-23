import {expect,test} from '@playwright/test'
import {loadRuntime} from '../helpers/runtime'

test('管理卡片、编辑器缩略图和鹰眼保留深色及透明画布背景',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const response=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Origin:rt.baseURL,Cookie:'session='+rt.session,
   ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf})},body:body===undefined?undefined:JSON.stringify(body)})
  const result=await response.json();expect(response.ok,JSON.stringify(result)).toBe(true);return result.data
 }
 const seed=Date.now().toString(36)
 // In the complete CI suite, earlier specs also create drawings. Exercise
 // the filtered result rather than assuming our two rows land on page one.
 // Also put the active drawing beyond the editor's first 60 thumbnails.
 for(let i=0;i<61;i++)await api('/screens','POST',{name:'AAA 分页预置 '+i,slug:'preview-page-'+seed+'-'+i,mode:'editable'})
 const make=async(name:string,slug:string,background:string)=>{
  const row=await api('/screens','POST',{name,slug,mode:'editable'})
  await api('/screens/'+row.id+'/draft','PUT',{expectedVersion:row.version,scene:{
   schemaVersion:1,mode:'editable',canvas:{width:320,height:160,background},layers:[{id:'main'}],assets:[],
   objects:[{id:'title',type:'text',layerId:'main',transform:[1,0,0,1,25,45],geometry:{width:240,height:50,text:'浅色设备名称'},style:{fontSize:16,fill:'#ffffff'},bindings:[],actions:[]}],
  }})
  return row
 }
 const dark=await make('缩略图深色验收','preview-dark-'+seed,'#193a4e')
 const transparent=await make('缩略图透明验收','preview-none-'+seed,'none')
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#/screens')
 await page.getByRole('searchbox',{name:'搜索画面名称或标识'}).fill('缩略图')
 for(const [row,expected] of [[dark,[25,58,78,255]],[transparent,[0,0,0,0]]] as const){
  const preview=page.getByRole('img',{name:row.name+' 预览'})
  await expect(preview).toBeVisible()
  await expect.poll(()=>preview.evaluate(node=>{
   const image=node as HTMLImageElement
   if(!image.complete||!image.naturalWidth)return null
   const canvas=document.createElement('canvas')
   canvas.width=canvas.height=8
   const ctx=canvas.getContext('2d')!
   ctx.drawImage(image,0,0,8,8)
   return Array.from(ctx.getImageData(0,0,1,1).data)
  })).toEqual(expected)
 }
 await page.getByRole('button',{name:'编辑画面：'+dark.name,exact:true}).click()
 const left=page.getByRole('complementary',{name:'资源面板'})
 await expect(left.getByRole('img',{name:'当前画面缩略图'}).locator('.mini-bg')).toHaveAttribute('fill','#193a4e')
 const current=left.getByRole('button',{name:'打开画面：'+dark.name,exact:true})
 await expect(current).toHaveCount(1)
 await left.getByRole('button',{name:/更多图纸/}).click()
 await expect(current).toHaveCount(1)
 await left.getByPlaceholder('搜索画面名称').fill('AAA 分页预置')
 await expect(current).toHaveCount(0)
 await left.getByPlaceholder('搜索画面名称').clear()
 await expect(current).toHaveCount(1)
 const right=page.getByRole('complementary',{name:'检查器'})
 await right.getByRole('tab',{name:'鹰眼',exact:true}).click()
 await expect(right.locator('.mini-bg')).toHaveAttribute('fill','#193a4e')
})
