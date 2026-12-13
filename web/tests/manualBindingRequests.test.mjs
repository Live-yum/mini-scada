import { test } from 'vitest'
import assert from 'node:assert/strict'
import {boundedBindingRequest,validateBindingSave} from '../src/features/screens/editor/bindings/manualBindingRequests'

test('binding response must identify the submitted screen and exact next revision',()=>{
 const id='a'.repeat(32),version='b'.repeat(32),response={screenId:id,versionId:version,screenVersion:3}
 assert.equal(validateBindingSave(response,id,2),response)
 for(const value of [null,{}, {...response,screenId:'c'.repeat(32)},{...response,versionId:'bad'},{...response,screenVersion:4}])assert.throws(()=>validateBindingSave(value,id,2))
 assert.throws(()=>validateBindingSave(response,id,Number.MAX_SAFE_INTEGER))
})

test('deadline rejects stalled work and aborts the actual transport',async()=>{
 const controller=new AbortController();let seen
 await assert.rejects(boundedBindingRequest(signal=>{seen=signal;return new Promise(()=>{})},controller,20),/取消或超时/)
 assert.equal(seen.aborted,true)
})

test('canceled reads do not start, and late responses cannot change the result',async()=>{
 const already=new AbortController();already.abort();let called=false
 await assert.rejects(boundedBindingRequest(()=>{called=true;return Promise.resolve('wrong')},already,1000))
 assert.equal(called,false)
 const controller=new AbortController();let finish
 const pending=boundedBindingRequest(()=>new Promise(resolve=>{finish=resolve}),controller,1000)
 await Promise.resolve();controller.abort();await assert.rejects(pending,/取消或超时/)
 finish('late')
})
