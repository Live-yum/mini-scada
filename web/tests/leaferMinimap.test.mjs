import {test,expect} from 'vitest'
import {beginMinimapPaint,paintMinimap} from '../src/components/editor/paintMinimap'

const style={line:'#ccddee',strong:'#112233',font:'sans-serif'}
const box={width:800,height:600,x:-20,y:40}
function recorder(){
 const calls=[]
 const names=['setTransform','clearRect','beginPath','rect','ellipse','closePath','moveTo','lineTo','fill','stroke','fillText']
 const context=Object.fromEntries(names.map(name=>[name,(...args)=>calls.push({name,args})]))
 const surface={context,pixelRatio:2,paint(){calls.push({name:'paint'})}}
 const draw=shapes=>paintMinimap(surface,{width:400,height:300},shapes,box,style)
 return {draw,calls,context,surface}
}
const base={width:20,height:10,matrix:[0,2,-2,0,220,130],strokeWidth:2}

test('鹰眼按工作区原点和实际像素缩放世界矩阵；描边不随父组变粗',()=>{
 const {draw,calls,context}=recorder()
 draw([{...base,kind:'ellipse',fill:'#203050',stroke:'#403000'}])
 expect(calls[0].args).toEqual([1,0,0,1,0,0])
 expect(calls[1]).toEqual({name:'clearRect',args:[0,0,400,300]})
 expect(calls[2].args).toEqual([0,1,-1,0,120,45])
 expect(calls.find(c=>c.name==='ellipse').args).toEqual([10,5,10,5,0,0,Math.PI*2])
 const stroke=calls.findIndex(c=>c.name==='stroke')
 expect(calls[stroke-1].args).toEqual([1,0,0,1,0,0])
 expect(context.lineWidth).toBe(4)
 expect(calls.at(-1).name).toBe('paint')
})

test('鹰眼保留开口折线、闭合多边形、文字和图片占位顺序，不请求资源',()=>{
 const {draw,calls,context}=recorder()
 const path={...base,points:[1,2,5,6,7,8],fill:'#123456',stroke:'#654321'}
 draw([{...path,kind:'polyline'},{...path,kind:'polygon'},
       {...base,kind:'text',text:'读数',fontSize:16},{...base,kind:'image'}])
 expect(calls.filter(c=>['stroke','fill','fillText','closePath'].includes(c.name)).map(c=>c.name))
  .toEqual(['stroke','closePath','fill','stroke','fillText','fill','stroke'])
 expect(calls.find(c=>c.name==='fillText').args).toEqual(['读数',0,16])
 expect(context.font).toBe('16px sans-serif')
 expect(context.fillStyle).toBe(style.line)
 expect(context.strokeStyle).toBe(style.strong)
 expect(calls.filter(c=>c.name==='paint')).toHaveLength(1)
})

test('鹰眼换到空场景时完整清空先前内容',()=>{
 const {draw,calls}=recorder()
 draw([{...base,kind:'rect'}])
 calls.length=0
 draw([])
 expect(calls.map(c=>c.name)).toEqual(['setTransform','clearRect','setTransform','paint'])
})


test('大图鹰眼允许分片绘制，只在一整张缩略图完成后发布',()=>{
 const {calls,surface}=recorder()
 const painter=beginMinimapPaint(surface,{width:400,height:300},box,style)
 painter.shape({...base,kind:'rect',fill:'#123456'})
 expect(calls.some(c=>c.name==='paint')).toBe(false)
 painter.shape({...base,kind:'text',text:'末尾图元'})
 painter.finish()
 expect(calls.filter(c=>['fill','fillText','paint'].includes(c.name)).map(c=>c.name))
  .toEqual(['fill','fillText','paint'])
})
