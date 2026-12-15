import {expect,it} from 'vitest'
import {checkLeafer,refreshTarget} from '../scripts/check-leafer.mjs'
import manifest from '../package.json'
import lock from '../package-lock.json'

it('requires one exact Leafer engine, UI and watcher family',()=>{
 const version=manifest.dependencies['leafer-ui']
 expect(checkLeafer(manifest,lock).version).toBe(version)
 const change=packages=>({...lock,packages:{...lock.packages,...packages}})
 const entry=lock.packages['node_modules/@leafer/core']
 expect(()=>checkLeafer(manifest,change({'node_modules/@leafer/core':{...entry,version:'0.0.1'}}))).toThrow(/Unexpected/)
 expect(()=>checkLeafer(manifest,change({'node_modules/x/node_modules/@leafer/core':entry}))).toThrow(/Unexpected/)
 expect(()=>checkLeafer(manifest,lock,()=>({name:'leafer-ui',version:'0.0.1'}))).toThrow(/Stale/)
 expect(()=>checkLeafer({dependencies:{'leafer-ui':'^'+version}},lock)).toThrow(/exact/)
})
it('only refreshes forward to a stable numeric tag',()=>{
 expect(refreshTarget('2.3.5','2.3.5')).toBeNull()
 expect(refreshTarget('2.3.9','2.3.10')).toBe('2.3.10')
 for(const tag of ['2.3.4','2.4.0-rc.1','latest','2.4.0 other','2.4.0+build','02.4.0',null])
  expect(()=>refreshTarget('2.3.5',tag)).toThrow()
})
