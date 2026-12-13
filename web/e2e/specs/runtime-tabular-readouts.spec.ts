import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('发布画布的数值格式使用真实等宽数字，单位、静态文本及未知态不被误改',async({page})=>{
 const rt=loadRuntime()
 const api=async(path:string,method='GET',body?:unknown)=>{
  const res=await fetch(rt.baseURL+'/api/v1'+path,{method,headers:{Cookie:'session='+rt.session,Origin:rt.baseURL,
   ...(method!=='GET'?{'X-CSRF-Token':rt.csrf}:{}),...(body!==undefined?{'Content-Type':'application/json'}:{})},
   body:body!==undefined?JSON.stringify(body):undefined})
  const json=await res.json()
  expect(res.ok,method+' '+path+': '+JSON.stringify(json)).toBe(true)
  return json.data
 }
 await page.addInitScript(()=>{
  const values:Record<string,{width:number,font:string,ready:boolean}>={}
  Object.assign(window,{readoutCanvasValues:values})
  const fill=CanvasRenderingContext2D.prototype.fillText
  CanvasRenderingContext2D.prototype.fillText=function(text,x,y,maxWidth?){
   if(['111.11 MPa','888.88 MPa','Label 888','—'].includes(text)){
    values[text]={width:this.measureText(text).width,font:this.font,ready:[...document.fonts].some(face=>face.family.includes('Mini SCADA Digits')&&face.status==='loaded')}
   }
   if(maxWidth===undefined)fill.call(this,text,x,y)
   else fill.call(this,text,x,y,maxWidth)
  }
 })
 const slug='tabular-readouts-'+Date.now().toString(36)
 const c=await api('/connections','POST',{name:'数值读出仿真 '+slug,protocol:'simulator'})
 const point=await api('/points','POST',{connectionId:c.id,code:'PV-'+slug,name:'压力',type:'float64',unit:'MPa',scanMs:100,
   historyMode:'off',source:{kind:'step',values:[111.11,888.88],intervalMs:1200}})
 const s=await api('/screens','POST',{name:'数字等宽回归',slug,mode:'editable'})
 const root='/screens/'+s.id
 const shape=(id:string,y:number,text:string,bindings:unknown[])=>({id,type:'text',layerId:'main',
  transform:[1,0,0,1,18,y],geometry:{width:212,height:50,text},style:{fontFamily:'Georgia',fontSize:28,textAlign:'right',fill:'#21384b'},
  bindings,actions:[]})
 await api(root+'/draft','PUT',{expectedVersion:s.version,scene:{
  schemaVersion:1,mode:'editable',canvas:{width:260,height:155,background:'#ffffff',fit:'none'},layers:[{id:'main'}],assets:[],objects:[
   shape('pv',10,'草稿读数',[{property:'text',op:'formatNumber',pointIds:[point.id],params:{decimals:2,suffix:' MPa'}}]),
   shape('label',66,'Label 888',[]),
  ],
 }})
 await api(root+'/publish','POST',{expectedVersion:s.version+1,confirmWarnings:true})
 await api('/connections/'+c.id+'/start','POST')
 await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
 await page.goto(rt.baseURL+'/view/'+slug)
 const cv=page.getByRole('img',{name:'组态画面'}).locator('canvas').first()
 await expect(cv).toBeVisible()
 const kept=await cv.elementHandle()
 const captured=()=>page.evaluate(()=>(window as unknown as {readoutCanvasValues:Record<string,{width:number,font:string,ready:boolean}>}).readoutCanvasValues)
 await expect.poll(async()=>{
  const v=await captured()
  return ['111.11 MPa','888.88 MPa'].every(key=>v[key]?.ready&&v[key].font.includes('Mini SCADA Digits'))
 },{timeout:15000}).toBe(true)
 const v=await captured()
 expect(v['111.11 MPa'].width).toBeGreaterThan(0)
 expect(v['111.11 MPa'].width).toBeCloseTo(v['888.88 MPa'].width,3)
 expect(v['Label 888'].font).toContain('Georgia')
 expect(v['Label 888'].font).not.toContain('Mini SCADA Digits')
 // Digits-only face must use normal per-glyph fallback for the suffix.
 const units=await cv.evaluate((canvas:HTMLCanvasElement)=>{
  const ctx=canvas.getContext('2d')!
  ctx.save()
  ctx.font='28px "Georgia", "Mini SCADA CJK", sans-serif'
  const source=ctx.measureText('MPa').width
  ctx.font='28px "Mini SCADA Digits", "Georgia", "Mini SCADA CJK", sans-serif'
  const combined=ctx.measureText('MPa').width
  ctx.restore()
  return [source,combined]
 })
 expect(units[0]).toBeCloseTo(units[1],3)
 expect(await cv.evaluate((el,old)=>el===old,kept)).toBe(true)
 // Discard the startup placeholder so this proves a later transition.
 await page.evaluate(()=>{delete (window as any).readoutCanvasValues['—']})
 await api('/connections/'+c.id+'/stop','POST',{})
 await expect.poll(async()=>Boolean((await captured())['—']),{timeout:12000}).toBe(true)
})
