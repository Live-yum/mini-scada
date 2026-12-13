import {expect,test} from '@playwright/test'
import {deflateSync} from 'node:zlib'
import {loadRuntime} from '../helpers/runtime'

function chunk(name:string,data:Buffer) {
 const size=Buffer.alloc(4), crc=Buffer.alloc(4)
 size.writeUInt32BE(data.length)
 const payload=Buffer.concat([Buffer.from(name),data])
 let checksum=0xffffffff
 for(const byte of payload){
  checksum^=byte
  for(let i=0;i<8;i++)checksum=(checksum>>>1)^(checksum&1?0xedb88320:0)
 }
 crc.writeUInt32BE((~checksum)>>>0)
 return Buffer.concat([size,payload,crc])
}
function pixel(index:number) {
 const header=Buffer.alloc(13)
 header.writeUInt32BE(1);header.writeUInt32BE(1,4);header[8]=8;header[9]=2
 return Buffer.concat([Buffer.from('89504e470d0a1a0a','hex'),chunk('IHDR',header),chunk('IDAT',deflateSync(Buffer.from([0,index,123,231]))),chunk('IEND',Buffer.alloc(0))])
}

test('large picture library limits mounted previews and finds assets outside the current page',async({page})=>{
 test.setTimeout(100_000)
 const rt=loadRuntime()
 const headers={Origin:rt.baseURL,Cookie:'session='+rt.session,'X-CSRF-Token':rt.csrf}
 const api=async(path:string,method='GET',body?:unknown)=>{
  const res=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{...headers,...(body?{'Content-Type':'application/json'}:{})},body:body?JSON.stringify(body):undefined})
  const json=await res.json()
  expect(res.status,JSON.stringify(json).slice(0,400)).toBe(200)
  return json.data
 }
 const screen=await api('/screens','POST',{name:'图片资源分页',slug:'asset-pagination',mode:'editable'})
 const route='/screens/'+screen.id
 const declared:{hash:string;mime:string;kind:string}[]=[]
 const total=85
 // Asset processing is deliberately serialized by the server; do not
 // exercise the unrelated concurrent-upload rejection in this fixture.
 for(let index=0;index<total;index++){
  const form=new FormData()
  form.set('file',new Blob([new Uint8Array(pixel(index))],{type:'image/png'}),'generated-pixel-'+index+'.png')
  const res=await fetch(rt.baseURL+'/api/v1'+route+'/assets',{method:'POST',body:form,headers})
  expect(res.status,await res.clone().text()).toBe(200)
  const {data}=await res.json()
  declared.push({hash:data.hash,mime:data.mime,kind:'image'})
 }
 const objects=declared.map((asset,i)=>({id:'img-'+i,type:'image',layerId:'main',transform:[1,0,0,1,i,10],geometry:{width:1,height:1,assetHash:asset.hash},style:{},visible:false,bindings:[],actions:[]}))
 await api(route+'/draft','PUT',{expectedVersion:screen.version,scene:{schemaVersion:1,mode:'editable',canvas:{width:240,height:160},layers:[{id:'main'}],objects,assets:declared}})
 const draft=await api(route+'/draft')
 const lastHash=draft.scene.assets.at(-1).hash
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/#'+route+'/edit')
 await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
 const resources=page.getByRole('complementary',{name:'资源面板'})
 await resources.getByRole('tab',{name:'资源',exact:true}).click()
 const pages=resources.getByRole('navigation',{name:'图片资源分页'})
 const inserts=resources.getByRole('button',{name:'插入图片',exact:true})
 await expect(inserts).toHaveCount(40)
 await expect(pages.getByRole('button',{name:'上一页图片'})).toBeDisabled()
 await pages.getByRole('button',{name:'下一页图片'}).click()
 await expect(inserts).toHaveCount(40)
 await pages.getByRole('button',{name:'下一页图片'}).click()
 await expect(inserts).toHaveCount(5)
 await expect(pages.getByRole('button',{name:'下一页图片'})).toBeDisabled()
 const search=resources.getByPlaceholder('搜索图片资源')
 await search.fill(draft.scene.assets[0].hash)
 await expect(inserts).toHaveCount(1)
 await search.fill('')
 await expect(inserts).toHaveCount(40)
 await expect(pages.getByRole('button',{name:'上一页图片'})).toBeDisabled()
 await page.getByRole('button',{name:'项目图片',exact:true}).click()
 await search.fill(lastHash)
 await expect(page.getByRole('button',{name:'图片资源分页',exact:true})).toBeVisible()
 await page.getByRole('button',{name:'当前引用',exact:true}).click()
 await search.fill(lastHash)
 await expect(inserts).toHaveCount(1)
 await inserts.click()
 await page.locator('.placement-overlay').click()
 await page.getByRole('button',{name:'保存草稿',exact:true}).click()
 await expect.poll(async()=>(await api(route+'/draft')).scene.objects.length).toBe(total+1)
 const saved=await api(route+'/draft')
 expect(saved.scene.objects).toHaveLength(total+1)
 expect(saved.scene.objects.at(-1).geometry.assetHash).toBe(lastHash)
 expect(saved.scene.objects.at(-1).visible).not.toBe(false)
 expect(saved.scene.assets).toEqual(draft.scene.assets)
})
