/** Test-only lineage for 5 existing simulated fill markers. No DOM, WebSocket, or paint hooks here. */
export const CADENCE_MS=250
export const MAX_DECODE_TICKS=512
export const CHANNELS=5
const PERIODS=[256,256,256,256,252] as const

export type Code=readonly [number,number,number,number,number]
export type RGBA=readonly [number,number,number,number]
export type Palette=readonly [RGBA,RGBA,RGBA,RGBA]
type Identity=Readonly<{generation:number;version:number;streamId:string}>
type Accepted=Identity&Readonly<{
 pointId:string; seq:number; quality:string; value:unknown;
 receivedTime:string; callbackAtMs:number
}>
type WindowTicket=symbol
type Submission=Readonly<{id:number;atMs:number;markers:readonly Accepted[]}>
type PaintObservation=Readonly<{drawId:number;submissionId:number;atMs:number;pixels:readonly RGBA[]}>
type Setup=Readonly<{
 identity:Identity; pointIds:readonly string[]; palette:Palette;
 epochMs:number; startsMs:number; endsMs:number; firstDecodeTick:number
}>
type Pending=Readonly<{
 id:number; bucket:number; submitAtMs:number; receiveTimes:readonly number[];
 callbackTimes:readonly number[]; seqs:readonly number[];
}>
type InvalidSubmission='outside-window'|'wrong-window'|'wrong-stream'|'old-submission'|'shape'|'unreliable'|'clock'|'expired'|'mixed'|'value'
type InvalidPaint='outside-window'|'wrong-window'|'superseded'|'old-draw'|'clock'|'pixels'|'duplicate'
const whole=(n:number)=>Number.isSafeInteger(n)&&n>=0

export function colorCode(tick:number):Code{
 if(!whole(tick))throw new RangeError('tick must be a nonnegative safe integer')
 const q=tick%256,d=q%4,r=tick%252
 return [d,(Math.floor(q/4)+d)%4,(Math.floor(q/16)+d)%4,(Math.floor(q/64)+d)%4,(r%4+Math.floor(r/4))%4]
}

export function simulatorSettings(channel:number,epochMs:number){
 if(!whole(channel)||channel>=CHANNELS||!whole(epochMs))throw new RangeError('invalid simulator epoch or channel')
 const values=Array.from({length:PERIODS[channel]},(_,tick)=>1+colorCode(tick)[channel])
 return {kind:'step' as const,values,intervalMs:CADENCE_MS,epochMs}
}

export function codebook(firstTick:number,count=MAX_DECODE_TICKS):ReadonlyMap<string,number>{
 if(!whole(firstTick)||!whole(count)||count===0||count>MAX_DECODE_TICKS||!whole(firstTick+count-1))throw new RangeError('invalid decode interval')
 const byCode=new Map<string,number>()
 for(let i=0;i<count;i++){
  const t=firstTick+i,code=colorCode(t).join('')
  if(byCode.has(code))throw Error('ambiguous codebook')
  byCode.set(code,t)
 }
 return byCode
}

export function colorBands(palette:Palette,defaultColor:string,unknownColor:string){
 const colors=palette.map(asCSS)
 if(new Set(colors).size!==4||!/^#[\da-f]{6}$/i.test(defaultColor)||!/^#[\da-f]{6}$/i.test(unknownColor)||
    colors.includes(unknownColor.toLowerCase())||unknownColor.toLowerCase()===defaultColor.toLowerCase())throw Error('invalid or ambiguous paint palette')
 return {ranges:colors.map((color,i)=>({min:i+1,max:i+2,color})),defaultColor,unknownColor}
}

const sameIdentity=(a:Identity,b:Identity)=>a.generation===b.generation&&a.version===b.version&&a.streamId===b.streamId
function asCSS(rgba:RGBA):string{
 if(rgba.length!==4||rgba[3]!==255||rgba.some(x=>!Number.isInteger(x)||x<0||x>255))throw Error('palette requires opaque 8-bit RGBA')
 return '#'+rgba.slice(0,3).map(x=>x.toString(16).padStart(2,'0')).join('')
}

export function receivedMS(iso:string):number|null{
 // A production simulator uses its read wall clock for both Read() and Received.
 // Compact WS transports RFC3339; truncation to milliseconds cannot change
 // the computed bucket when the diagnostic epoch and cadence are integer ms.
 if(typeof iso!=='string'||!/^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,9})?Z$/.test(iso))return null
 const t=Date.parse(iso)
 if(!Number.isFinite(t)||new Date(t).toISOString().slice(0,19)!==iso.slice(0,19))return null
 return t
}

/** Only actual, already-accepted values consumed by a real scene draw are submitted.
 *  Browser adapter must associate draw and submission IDs in the same actual
 *  paint pass. A WS frame alone is not a witness, nor a guessed newest entry.
 */
export function createPixelCohort(){
 let active:Setup|undefined,token:WindowTicket|undefined,book:ReadonlyMap<string,number>|undefined
 let pending:Pending|undefined,lastSubmit=0,lastDraw=0,lastPixelBucket=-1
 let paletteIndex:ReadonlyMap<string,number>|undefined
 function begin(config:Setup):WindowTicket{
  if(!whole(config.identity.generation)||!whole(config.identity.version)||!config.identity.streamId||
   !whole(config.epochMs)||!Number.isFinite(config.startsMs)||!Number.isFinite(config.endsMs)||config.startsMs<config.epochMs||
   config.endsMs<=config.startsMs||config.endsMs-config.startsMs>70_000||
   config.pointIds.length!==CHANNELS||new Set(config.pointIds).size!==CHANNELS||config.pointIds.some(id=>!id))throw Error('invalid window or markers')
  const firstObservationTick=Math.floor((config.startsMs-config.epochMs)/CADENCE_MS)
  const lastObservationTick=Math.ceil((config.endsMs-config.epochMs)/CADENCE_MS)-1
  if(config.firstDecodeTick>firstObservationTick||config.firstDecodeTick+MAX_DECODE_TICKS<=lastObservationTick)throw Error('decode range missing observation interval')
  const palette=new Map(config.palette.map((rgba,i)=>[asCSS(rgba),i]))
  if(palette.size!==4)throw Error('palette must have four distinct colors')
  const nextBook=codebook(config.firstDecodeTick)
  active={...config,identity:{...config.identity},pointIds:[...config.pointIds]}
  book=nextBook;paletteIndex=palette
  pending=undefined;lastSubmit=0;lastDraw=0;lastPixelBucket=-1
  token=Symbol('cohort-run')
  return token
 }
 function close(ticket:WindowTicket):boolean{
  if(!active||ticket!==token)return false
  active=undefined;token=undefined;book=undefined;paletteIndex=undefined;pending=undefined
  return true
 }
 function submit(ticket:WindowTicket,s:Submission):{ok:true;bucket:number}|{ok:false;reason:InvalidSubmission}{
  const win=active
  if(!win||ticket!==token)return {ok:false,reason:'wrong-window'}
  if(!Number.isFinite(s.atMs)||s.atMs<win.startsMs||s.atMs>=win.endsMs)return {ok:false,reason:'outside-window'}
  if(!whole(s.id)||s.id<=lastSubmit)return {ok:false,reason:'old-submission'}
  // A genuine newer submitted scene replaces the pending old scene even if
  // the newer marker vector is mixed, stale or otherwise unmeasurable.
  lastSubmit=s.id;pending=undefined
  if(s.markers.length!==CHANNELS)return {ok:false,reason:'shape'}
  const byId=new Map(s.markers.map(marker=>[marker.pointId,marker]))
  const receiveTimes:number[]=[],callbackTimes:number[]=[],seqs:number[]=[]
  let bucket:number|undefined
  for(let j=0;j<CHANNELS;j++){
   const m=byId.get(win.pointIds[j])
   if(!m)return {ok:false,reason:'shape'}
   if(!sameIdentity(win.identity,m))return {ok:false,reason:'wrong-stream'}
   if(m.quality!=='good'||!whole(m.seq)||m.seq===0)return {ok:false,reason:'unreliable'}
   const at=receivedMS(m.receivedTime)
   if(at===null||!Number.isFinite(m.callbackAtMs)||at>m.callbackAtMs||m.callbackAtMs>s.atMs)return {ok:false,reason:'clock'}
   const t=Math.floor((at-win.epochMs)/CADENCE_MS)
   if(t<win.firstDecodeTick||t>=win.firstDecodeTick+MAX_DECODE_TICKS)return {ok:false,reason:'expired'}
   if(bucket!==undefined&&bucket!==t)return {ok:false,reason:'mixed'}
   bucket=t
   if(m.value!==1+colorCode(t)[j])return {ok:false,reason:'value'}
   receiveTimes.push(at);callbackTimes.push(m.callbackAtMs);seqs.push(m.seq)
  }
  if(bucket===undefined)return {ok:false,reason:'shape'}
  pending={id:s.id,bucket,submitAtMs:s.atMs,receiveTimes,callbackTimes,seqs}
  return {ok:true,bucket}
 }
 function paint(ticket:WindowTicket,p:PaintObservation):{ok:true;bucket:number;preWindow:boolean;agesMs:number[];callbackToPixelMs:number[];submitToPixelMs:number;seqs:readonly number[]}|{ok:false;reason:InvalidPaint}{
  const win=active
  if(!win||ticket!==token)return {ok:false,reason:'wrong-window'}
  if(!Number.isFinite(p.atMs)||p.atMs<win.startsMs||p.atMs>=win.endsMs)return {ok:false,reason:'outside-window'}
  if(pending?.id!==p.submissionId)return {ok:false,reason:'superseded'}
  if(!whole(p.drawId)||p.drawId<=lastDraw)return {ok:false,reason:'old-draw'}
  lastDraw=p.drawId
  if(p.atMs<pending.submitAtMs)return {ok:false,reason:'clock'}
  if(p.pixels.length!==CHANNELS)return {ok:false,reason:'pixels'}
  let code=''
  for(const pixel of p.pixels){
   let css:string
   try{css=asCSS(pixel)}catch{return {ok:false,reason:'pixels'}}
   const color=paletteIndex?.get(css)
   if(color===undefined)return {ok:false,reason:'pixels'}
   code+=color
  }
  if(book?.get(code)!==pending.bucket)return {ok:false,reason:'pixels'}
  if(pending.bucket<=lastPixelBucket)return {ok:false,reason:'duplicate'}
  lastPixelBucket=pending.bucket
  return {ok:true,bucket:pending.bucket,preWindow:pending.receiveTimes.every(ms=>ms<win.startsMs),
   agesMs:pending.receiveTimes.map(ms=>p.atMs-ms),
   callbackToPixelMs:pending.callbackTimes.map(ms=>p.atMs-ms),
   submitToPixelMs:p.atMs-pending.submitAtMs,seqs:[...pending.seqs]}
 }
 return {begin,submit,paint,close}
}
