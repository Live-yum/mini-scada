import { expect,it } from 'vitest'
import { qualityStatus } from '../src/shared/presentation/qualityStatus'

it('does not map invalid, unknown or unavailable readings to normal',()=>{
 expect(qualityStatus('good')).toEqual({quality:'good',label:'正常',tone:'normal'})
 expect(qualityStatus('uncertain').tone).toBe('warning')
 expect(qualityStatus('bad').tone).toBe('invalid')
 expect(qualityStatus('stale')).toEqual({quality:'stale',label:'过期',tone:'unavailable'})
 for(const value of [undefined,null,'offline','Good','constructor','__proto__',0,{}]){
  expect(qualityStatus(value)).toEqual({quality:'unknown',label:'未知',tone:'unavailable'})
 }
})
