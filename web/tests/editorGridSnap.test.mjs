import {test} from 'vitest'
import assert from 'node:assert/strict'
import {gridSnapDelta} from '../src/features/screens/editor/editorGridSnap'

test('snaps a moved axis to a grid line using a fixed screen-pixel tolerance',()=>{
 const at={x:97,y:46}
 assert.deepEqual(gridSnapDelta(at,{x:20,y:0},20,1),{x:23,y:0})
 assert.deepEqual(gridSnapDelta(at,{x:20,y:0},20,2),{x:20,y:0})
 assert.deepEqual(gridSnapDelta(at,{x:21,y:13},20,2),{x:23,y:14})
 assert.deepEqual(gridSnapDelta(at,{x:-134,y:0},20,1),{x:-137,y:0})
})

test('does not snap clicks or malformed world coordinates',()=>{
 const at={x:13,y:99}
 assert.deepEqual(gridSnapDelta(at,{x:0,y:0},20,1),{x:0,y:0})
 const movement={x:17,y:5}
 for(const invalid of [0,-1,Infinity,NaN])assert.equal(gridSnapDelta(at,movement,20,invalid),movement)
})
