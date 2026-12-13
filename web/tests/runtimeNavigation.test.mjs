import { test } from 'vitest'
import assert from 'node:assert/strict'
import {expectedNavigationVersion,navigationPath} from '../src/features/runtime/runtimeNavigation'

test('only a unique valid target version is accepted',()=>{
 const id='a'.repeat(32)
 assert.equal(expectedNavigationVersion(''),'')
 assert.equal(expectedNavigationVersion(`?version=${id}`),id)
 for(const query of ['?version=','?version=../x',`?version=${id}&version=${id}`])assert.throws(()=>expectedNavigationVersion(query))
})

test('navigation responses are bound to source, object and target, and generate local paths only',()=>{
 const version='a'.repeat(32),target='b'.repeat(32),targetVersion='c'.repeat(32),data={versionId:version,objectId:'item',targetScreenId:target,targetVersionId:targetVersion,targetSlug:'control-room'}
 assert.equal(navigationPath(data,version,'item',target),`/view/control-room?version=${targetVersion}`)
 for(const bad of [{versionId:'d'.repeat(32)},{objectId:'other'},{targetScreenId:'e'.repeat(32)},{targetVersionId:'../'},{targetSlug:'//example.com'},{targetSlug:'room?x=1'}])assert.throws(()=>navigationPath({...data,...bad},version,'item',target))
})

test('a trigger-aware response must name the same gesture',()=>{
 const version='a'.repeat(32),target='b'.repeat(32),targetVersion='c'.repeat(32)
 const data={versionId:version,objectId:'item',targetScreenId:target,targetVersionId:targetVersion,targetSlug:'control-room'}
 assert.equal(navigationPath({...data,trigger:'dblclick'},version,'item',target,'dblclick'), `/view/control-room?version=${targetVersion}`)
 assert.throws(()=>navigationPath({...data,trigger:'click'},version,'item',target,'dblclick'))
 assert.throws(()=>navigationPath(data,version,'item',target,'dblclick'))
})
