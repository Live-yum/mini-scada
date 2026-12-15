import {describe, it, expect} from 'vitest'
import {iconPresets,galleryPresets} from '../src/components/editor/editorPresets'
import {industrialCatalog, catalogPreviewBounds} from '../src/components/editor/industrialCatalog'
import {projectCatalog} from '../src/components/editor/projectCatalog'

describe('shared Leafer symbol projection',()=>{
  it('keeps every native path, text and style; never rewrites insertion geometry',()=>{
    const symbols=[...iconPresets,...galleryPresets,...industrialCatalog.filter(s=>'objects' in s)]
    for(const {objects} of symbols){
      const saved=JSON.stringify(objects)
      const {box,shapes}=projectCatalog(objects,88,64)
      expect(shapes.length).toBe(objects.length)
      expect(box.width/box.height).toBeCloseTo(88/64)
      for(const [i,shape] of shapes.entries()){
        const item=objects[i]
        expect(shape.matrix).toEqual([1,0,0,1,item.x??0,item.y??0])
        expect(shape.fill).toBe(item.style?.fill??'transparent')
        if(item.style?.strokeWidth)expect(shape.stroke).toBe(item.style.stroke)
        if(item.type==='text')expect(shape.text).toBe(item.text)
        if(item.points)expect(shape.points).toEqual(item.points.flatMap(p=>[p.x,p.y]))
      }
      expect(JSON.stringify(objects)).toBe(saved)
    }
  })
  it('centers negative local vertices; scales symbol strokes instead of minimap strokes',()=>{
    const path={type:'polyline',x:3,y:5,points:[{x:-10,y:-2},{x:10,y:2}],style:{stroke:'#123456',strokeWidth:2},closed:true}
    expect(catalogPreviewBounds([path])).toEqual({x:-13,y:-3,width:32,height:16})
    const {shapes,box}=projectCatalog([path],64,64)
    expect(box).toEqual({x:-13,y:-11,width:32,height:32})
    expect(shapes[0]).toMatchObject({kind:'polygon',stroke:'#123456',strokeWidth:4,fill:'transparent'})
  })
  it('accepts no external paints or image sources',()=>{
    const objects=[{type:'rect',style:{fill:'url(#pattern)',stroke:'var(--color)',strokeWidth:1}},{type:'image'}]
    const {shapes}=projectCatalog(objects,32,24)
    expect(shapes).toHaveLength(1)
    expect(shapes[0].fill).toBe('transparent')
    expect(shapes[0].stroke).toBeUndefined()
  })
})
