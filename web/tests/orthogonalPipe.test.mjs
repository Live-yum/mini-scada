import { describe, expect, it } from 'vitest'
import { orthogonalPipeGeometry, orthogonalPipeRoute, orthogonalPipePath, orthogonalPipePathGeometry } from '../src/shared/scene/model/orthogonalPipe'

describe('orthogonal pipe geometry on V1 polyline', () => {
  it('constructs both elbow orders and keeps reverse endpoint order', () => {
    const start = {x: 99.12341, y: 60}, end = {x: 10, y: 25}
    expect(orthogonalPipeRoute(start, end, false)).toEqual([{x:99.123,y:60},{x:10,y:60},{x:10,y:25}])
    expect(orthogonalPipeRoute(start, end, true)).toEqual([{x:99.123,y:60},{x:99.123,y:25},{x:10,y:25}])
    expect(orthogonalPipeGeometry(start, end, true)).toEqual({
      transform:[1,0,0,1,10,25],
      geometry:{width:89.123,height:35,points:[{x:89.123,y:35},{x:89.123,y:0},{x:0,y:0}]},
    })
  })
  it('omits redundant straight elbows and rejects invalid/collapsed endpoints', () => {
    expect(orthogonalPipeGeometry({x:5,y:9}, {x:5,y:4}, false)).toEqual({
      transform:[1,0,0,1,5,4],
      geometry:{width:1,height:5,points:[{x:0,y:5},{x:0,y:0}]},
    })
    expect(orthogonalPipeGeometry({x:1,y:2}, {x:1.0001,y:2}, false)).toBeNull()
    expect(orthogonalPipeGeometry({x:Infinity,y:2}, {x:10,y:20}, false)).toBeNull()
    expect(orthogonalPipeGeometry({x:0,y:0}, {x:100001,y:20}, false)).toBeNull()
    expect(orthogonalPipeGeometry({x:-100000,y:0}, {x:100000,y:20}, false)).toBeNull()
  })
})

describe('waypoint routing', () => {
 const leg = (x,y,verticalFirst=false) => ({point:{x,y},verticalFirst})
 it('keeps both independent bend directions, visits in order and includes intermediate extrema', () => {
   const legs=[leg(50,60),leg(200,20,true),leg(100,100,false)]
   expect(orthogonalPipePath(legs)).toEqual([{x:50,y:60},{x:50,y:20},{x:200,y:20},{x:100,y:20},{x:100,y:100}])
   expect(orthogonalPipePathGeometry(legs)).toEqual({transform:[1,0,0,1,50,20],geometry:{width:150,height:80,points:[
    {x:0,y:40},{x:0,y:0},{x:150,y:0},{x:50,y:0},{x:50,y:80},
   ]}})
 })
 it('rejects collapsed, non-finite and over-bounded routes', () => {
   expect(orthogonalPipePath([leg(2,3),leg(2.0004,3),leg(5,6)])).toBeNull()
   expect(orthogonalPipePath([leg(0,0),leg(1,2),leg(3,NaN)])).toBeNull()
   expect(orthogonalPipePath(Array.from({length:129},(_,i)=>leg(i,i)))).toBeNull()
   expect(orthogonalPipePathGeometry([leg(0,0),leg(-80000,20),leg(80000,10)])).toBeNull()
 })
})
