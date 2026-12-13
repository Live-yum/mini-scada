import { expect,test } from 'vitest'
import { equalSpacing } from '../src/features/screens/editor/editorDistribution.ts'
const b=(id,x,y,width,height,rotation=0)=>({id,x,y,width,height,rotation})

test('horizontal edge spacing preserves both end objects and handles mixed widths',()=>{
 const boxes=[b('r',110,0,10,10),b('m',28,0,20,10),b('l',10,0,10,10)]
 expect(equalSpacing(boxes,'x')).toEqual([{id:'m',dx:27,dy:0}])
 expect(boxes[1].x).toBe(28)
 expect(equalSpacing([boxes[0],b('m',55,0,20,10),boxes[2]],'x')).toEqual([])
})

test('vertical spacing projects rotated rectangles onto canvas axes',()=>{
 const moves=equalSpacing([b('above',0,0,20,10),b('middle',0,20,30,10,90),b('below',0,100,20,10)],'y')
 expect(moves?.[0]?.id).toBe('middle')
 expect(moves?.[0]?.dx).toBe(0)
 expect(moves?.[0]?.dy).toBeCloseTo(30)
})

test('insufficient space, repeated IDs and invalid coordinates fail atomically',()=>{
 expect(equalSpacing([b('a',0,0,30,10),b('b',5,0,30,10),b('c',10,0,30,10)],'x')).toBeNull()
 expect(equalSpacing([b('a',0,0,10,10),b('a',20,0,10,10),b('c',80,0,10,10)],'x')).toBeNull()
 expect(equalSpacing([b('a',0,0,10,10),b('b',Infinity,0,10,10),b('c',80,0,10,10)],'x')).toBeNull()
})
