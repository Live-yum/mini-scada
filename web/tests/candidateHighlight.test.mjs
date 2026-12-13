import { test } from 'vitest'
import assert from 'node:assert/strict'
import {highlightPosition} from '../src/features/screens/editor/bindings/candidateHighlight'

const scene={canvas:{width:200,height:100}}
test('candidate coordinates become percentage positions inside the staged canvas', () => {
  assert.deepEqual(highlightPosition({x:0,y:0},scene),{left:0,top:0})
  assert.deepEqual(highlightPosition({x:100,y:50},scene),{left:50,top:50})
  assert.deepEqual(highlightPosition({x:200,y:100},scene),{left:100,top:100})
  assert.deepEqual(highlightPosition({x:1,y:1},scene),{left:0.5,top:1})
  assert.deepEqual(highlightPosition({x:33.333,y:66.666},scene),{left:16.67,top:66.67})
  // Coordinates beyond the canvas are clamped so the marker stays visible.
  assert.deepEqual(highlightPosition({x:400,y:300},scene),{left:100,top:100})
})

test('invalid coordinates or scenes never produce a marker', () => {
  for(const candidate of [null,undefined,[],{},{x:null,y:1},{x:1,y:'2'},{x:NaN,y:1},{x:Infinity,y:1},{x:-1,y:1},{x:1,y:-1},{x:100001,y:1}]){
    assert.equal(highlightPosition(candidate,scene),null)
  }
  for(const value of [null,undefined,[],{},{canvas:null},{canvas:{}},{canvas:{width:0,height:100}},{canvas:{width:100,height:-1}},{canvas:{width:NaN,height:100}},{canvas:{width:'100',height:100}}]){
    assert.equal(highlightPosition({x:1,y:1},value),null)
  }
})
