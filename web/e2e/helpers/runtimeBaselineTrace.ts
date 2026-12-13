import type { CDPSession } from '@playwright/test'

type GCTrace =
  | { status: 'unavailable' | 'timed-out' }
  | { status: 'observed'; lostEvents: boolean; traceEvents: number; minor: number; major: number; totalPauseMs: number; maxPauseMs: number }

/**
 * Optional separate diagnostic, not part of the normal timing matrix.
 * Only the top-level complete GC events are counted; nested V8 slices
 * would double-count pause time. No raw browser trace is persisted.
 */
export async function collectBaselineGC(cdp: CDPSession, enabled: boolean): Promise<()=>Promise<GCTrace|null>> {
  if (!enabled) return async()=>null
  let traceEvents=0,minor=0,major=0,total=0,max=0
  const consume=(packet:{value:Array<{name?:unknown;ph?:unknown;dur?:unknown}>})=>{
    traceEvents+=packet.value.length
    for(const item of packet.value){
      if(item.ph!=='X'||typeof item.dur!=='number'||!Number.isFinite(item.dur)||item.dur<0)continue
      if(item.name==='MinorGC')minor++
      else if(item.name==='MajorGC')major++
      else continue
      total+=item.dur/1000
      max=Math.max(max,item.dur/1000)
    }
  }
  cdp.on('Tracing.dataCollected',consume)
  try{
    await cdp.send('Tracing.start',{
      transferMode:'ReportEvents',
      traceConfig:{includedCategories:['devtools.timeline','v8','disabled-by-default-v8.gc'],traceBufferSizeInKb:16384},
    })
  }catch{
    cdp.off('Tracing.dataCollected',consume)
    return async()=>({status:'unavailable'})
  }
  let pending:Promise<GCTrace>|undefined
  return ()=>pending??=(async()=>{
    let finish:(value:boolean|null)=>void=()=>{}
    const signal=new Promise<boolean|null>(resolve=>{finish=resolve})
    const completed=(event:{dataLossOccurred:boolean})=>finish(event.dataLossOccurred)
    cdp.once('Tracing.tracingComplete',completed)
    const watchdog=setTimeout(()=>finish(null),5000)
    try{
      await cdp.send('Tracing.end')
      const lost=await signal
      if(lost===null)return {status:'timed-out'}
      if(!traceEvents)return {status:'unavailable'}
      return {status:'observed',lostEvents:lost,traceEvents,minor,major,totalPauseMs:Math.round(total*100)/100,maxPauseMs:Math.round(max*100)/100}
    }catch{
      return {status:'unavailable'}
    }finally{
      clearTimeout(watchdog)
      cdp.off('Tracing.dataCollected',consume)
      cdp.off('Tracing.tracingComplete',completed)
    }
  })()
}
