import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

// Original synthetic acceptance scene, not a claim about any plant or source drawing.
test('水处理仿真：液位、泵阀、流动和历史入口经过发布后可只读运行', async ({page}) => {
  const rt=loadRuntime(),base=rt.baseURL
  async function api(path:string,method='GET',body?:unknown){
    const response=await fetch(base+'/api/v1'+path,{method,headers:{
      Cookie:'session='+rt.session,Origin:base,
      ...(body===undefined?{}:{'Content-Type':'application/json','X-CSRF-Token':rt.csrf}),
    },body:body===undefined?undefined:JSON.stringify(body)})
    const data=await response.json()
    expect(response.ok,`${method} ${path}: ${response.status} ${JSON.stringify(data)}`).toBe(true)
    return data.data??data
  }
  const run=Date.now().toString(36).toUpperCase(),slug='water-site-'+run.toLowerCase()
  const source=await api('/connections','POST',{name:'水处理只读仿真 '+run,protocol:'simulator',options:{}})
  try{
    async function point(code:string,name:string,value:number|boolean,unit=''){
      const row=await api('/points','POST',{connectionId:source.id,code:'WATER.'+run+'.'+code,name,unit,
        type:typeof value==='boolean'?'bool':'float64',scanMs:250,historyMode:'off',historyMs:1000,source:typeof value==='boolean'?{kind:'bool',value,toggleMs:0}:{kind:'constant',value}})
      return row.id as string
    }
    const raw=await point('RAW.LEVEL','原水液位',40,'%'),clean=await point('CLEAN.LEVEL','清水液位',70,'%')
    const pump=await point('PUMP.RUN','提升泵运行',true),backup=await point('BACKUP.RUN','备用泵运行',false)
    const valve=await point('VALVE.OPEN','进水阀开度',true),pressure=await point('PRESSURE','出口压力',42.5,'kPa')
    const flow=await point('FLOW.VALUE','流量',83,'m³/h')
    const shape=(id:string,type:string,x:number,y:number,geometry:object,style:object,bindings:unknown[]=[],actions:unknown[]=[])=>({
      id,type,layerId:'main',transform:[1,0,0,1,x,y],geometry,style,bindings,actions,
    })
    const rule=(property:string,op:string,id:string,params:object)=>({property,op,pointIds:[id],params})
    const color=(id:string,property='fill')=>rule(property,'enumColor',id,{trueColor:'#148554',falseColor:'#785120',unknownColor:'#8455af'})
    const tank=(id:string,x:number,pointID:string)=>shape(id,'rect',x,30,{width:100,height:100},{stroke:'#24374b',strokeWidth:2,fill:'#0179bd'},[
      rule('level','mapRange',pointID,{ranges:[{min:0,max:50,level:.4},{min:50,max:100,level:.7}],defaultLevel:0,unknownLevel:.2}),
      rule('fill','rangeColor',pointID,{ranges:[{min:0,max:100,color:'#0179bd'}],defaultColor:'#677688',unknownColor:'#8455af'}),
    ])
    const numeric=(id:string,x:number,pointID:string)=>shape(id,'text',x,196,{width:95,height:30,text:'读数'},{fill:'#24374b',fontSize:20},
      [rule('text','formatNumber',pointID,{decimals:1})],[{type:'history',trigger:'click',pointId:pointID}])
    const caption=(id:string,x:number,y:number,text:string)=>shape(id,'text',x,y,{width:115,height:22,text},{fill:'#24374b',fontSize:14})
    const scene={schemaVersion:1,mode:'editable',canvas:{width:520,height:240,background:'#ffffff',fit:'none',align:'top-left'},
      layers:[{id:'main'}],assets:[],objects:[
        tank('raw',20,raw),tank('clean',388,clean),
        shape('feed','polyline',120,94,{points:[{x:0,y:0},{x:64,y:0},{x:64,y:6},{x:268,y:6}]},
          {stroke:'#148554',strokeWidth:6},[color(pump,'stroke'),rule('flow','bool',pump,{})]),
        shape('lift','ellipse',185,75,{width:60,height:50},{fill:'#dddddd'},[color(pump)]),
        shape('reserve','ellipse',185,135,{width:60,height:45},{fill:'#dddddd'},[color(backup)]),
        shape('intake','rect',145,80,{width:30,height:28},{fill:'#dddddd'},[color(valve)]),
        shape('filter','rect',265,76,{width:60,height:42},{fill:'#ecf4fa',stroke:'#24374b',strokeWidth:1}),
        shape('dosing','rect',336,68,{width:29,height:51},{fill:'#edf6f5',stroke:'#24374b',strokeWidth:1}),
        numeric('pressure-reading',268,pressure),numeric('flow-reading',400,flow),
        caption('raw-label',22,8,'原水池'),caption('clean-label',393,8,'清水池'),caption('lift-label',188,55,'提升泵'),
        caption('reserve-label',182,178,'备用泵'),caption('filter-label',261,52,'过滤器'),caption('dosing-label',328,46,'加药'),
      ]}
    const drawing=await api('/screens','POST',{name:'水处理只读标杆（仿真）',slug,mode:'editable'})
    const path='/screens/'+drawing.id
    await api(path+'/draft','PUT',{expectedVersion:drawing.version,scene})
    const draft=await api(path+'/draft')
    expect(draft.scene.objects).toHaveLength(scene.objects.length)
    expect(draft.scene.objects.find((o:any)=>o.id==='feed').bindings.map((b:any)=>b.property)).toEqual(['stroke','flow'])
    const current=await api(path)
    await api(path+'/publish','POST',{expectedVersion:current.version,confirmWarnings:true})
    expect((await api(path)).publishedVersionId).toBe(draft.versionId)
    await api('/connections/'+source.id+'/start','POST',{})
    await page.context().addCookies([{name:'session',value:rt.session,domain:'127.0.0.1',path:'/'}])
    await page.goto(base+'/view/'+slug)
    const surface=page.getByRole('img',{name:'组态画面'})
    const canvas=surface.locator('canvas').first()
    await expect(canvas).toBeVisible()
    const pixel=(x:number,y:number)=>canvas.evaluate((el:HTMLCanvasElement,{x,y})=>{
      const a=el.getContext('2d')!.getImageData(Math.round(x*el.width/520),Math.round(y*el.height/240),1,1).data
      return [...a]
    },{x,y})
    // Same height in the two tank interiors: 40% tank is empty, 70% tank filled.
    await expect.poll(async()=> (await pixel(62,70))[3]).toBe(0)
    await expect.poll(()=>pixel(426,70)).toEqual([1,121,189,255])
    await expect.poll(()=>pixel(61,113)).toEqual([1,121,189,255])
    await expect.poll(()=>pixel(215,99)).toEqual([20,133,84,255])
    await expect.poll(()=>pixel(215,153)).toEqual([120,81,32,255])
    await expect.poll(()=>pixel(157,93)).toEqual([20,133,84,255])
    const band=()=>canvas.evaluate((el:HTMLCanvasElement)=>{
      const sx=el.width/520, sy=el.height/240
      const px=el.getContext('2d')!.getImageData(Math.round(247*sx),Math.round(99*sy),Math.max(1,Math.round(18*sx)),1).data
      return [...px].join(',')
    })
    const first=await band()
    await expect.poll(band).not.toBe(first)
    const box=(await surface.boundingBox())!
    await page.mouse.click(box.x+280*box.width/520,box.y+209*box.height/240)
    await expect(page.getByRole('region',{name:'图元多点历史'})).toBeVisible()
    await api('/connections/'+source.id+'/stop','POST',{})
    await expect.poll(()=>pixel(215,99)).toEqual([132,85,175,255])
    await expect(page.getByRole('button',{name:'保存草稿'})).toHaveCount(0)
  } finally { await api('/connections/'+source.id+'/stop','POST',{}) }
})
