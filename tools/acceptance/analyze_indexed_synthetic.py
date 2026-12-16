from pathlib import Path
import json,math,statistics,sys
def descr(values):
  if not values:return None
  assert all(isinstance(y,(float,int)) and y>=0 and math.isfinite(y) for y in values)
  a=sorted(values)
  near=lambda f:round(a[math.ceil(len(a)*f)-1],3)
  return {'n':len(a),'p50':near(.5),'p95':near(.95),'p99':near(.99),'max':near(1)}
def analyze(f):
  a=json.loads(f.read_text());c=a['capture'];mode=c['mode'];sample=c['samples']
  assert a['points'] in [32,10000,20000] and c['seen']==a['points']
  assert c['observedEncoding']==('indexed-v1' if a['transport']=='indexed' else ('legacy' if a['n']==33 else 'compact-v1'))
  assert all(c['cycles'].get(k,0)==0 for k in ('streamChanged','invalidated','wrongNode','geometry','readbackFailure'))
  assert unique(sample,'bucket')
  full=[s for s in sample if c['nominalStart']<=s['bucket']<c['nominalEnd']]
  all_full=c['nominalEnd']-c['nominalStart']
  assert all_full==(31 if a['n']==33 else 239) or all_full==(32 if a['n']==33 else 240)
  assert all(s['atMs']>=c['startsMs'] and s['atMs']<c['observeEndsMs'] for s in sample)
  assert all(len(s['agesMs'])==5 and len(s['callbackToPixelMs'])==5 for s in sample)
  d={k:v for k,v in a.items() if k!='capture'}
  d.update(name=f.stem,mode=mode,oscillatingWindowMs=c['windowMs'],followupMs=c['observeEndsMs']-c['endsMs'],
           frames=descr(c['frameGapMs']),framesOver50=sum(x>50 for x in c['frameGapMs']),
           framesOver150=sum(x>150 for x in c['frameGapMs']),readback=descr(c['readMs']),
           drawGaps=descr(c['drawGapMs']),nominalFull=all_full,cycles=c['cycles'])
  if mode=='pixels':
   within=sum(max(x['agesMs'])<=250 for x in full)
   critical=[(x,max(range(5),key=x['agesMs'].__getitem__)) for x in full]
   d.update(fullAtOrBelow250=within,fullOver250=len(full)-within,fullNotVerifiedByTail=all_full-len(full),
            matchedAll=len(sample),preWindow=sum(x['preWindow'] for x in sample),matchedInTail=sum(x['atMs']>=c['endsMs'] for x in full),
            age=descr([max(x['agesMs']) for x in full]),
            collectorToCallback=descr([x['agesMs'][k]-x['callbackToPixelMs'][k] for x,k in critical]),
            callbackToPixel=descr([x['callbackToPixelMs'][k] for x,k in critical]),
            visibleHold=max((x['durationMs'] for x in c['holds']),default=None),
            visiblePast250=max((x['staleHoldMs'] for x in c['holds']),default=None))
   d['matchedCohortComponents']={
      'trueCollectorSpan':descr([max(x['agesMs'])-min(x['agesMs']) for x in full]),
      'earliestToLatestParsedCallback':descr([max(x['callbackToPixelMs'])-min(x['callbackToPixelMs']) for x in full]),
      'latestParsedCallbackToPhysicalPixel':descr([min(x['callbackToPixelMs']) for x in full]),
      'actualSubmitToPhysicalPixel':descr([x['submitToPixelMs'] for x in full]),
      'oneSequence':sum(len(set(x['seqs']))==1 for x in full),
   }
   if 'pointPixels' in c:
    z=[x for x in c['pointPixels'] if c['nominalStart']<=x['bucket']<c['nominalEnd']]
    assert len(z)==len({(x['marker'],x['bucket']) for x in z})
    on=sum(x['ageMs']<=250 for x in z)
    d['secondaryPointTransition']={'expectedFiveTimesNominal':5*all_full,'onTime':on,
          'late':len(z)-on,'unconfirmed':5*all_full-len(z),'age':descr([x['ageMs']for x in z]),
          'callbackToPixel':descr([x['callbackMs']for x in z]),
          'perMarker':[descr([x['ageMs']for x in z if x['marker']==i])for i in range(5)]}
  return d
def unique(rows,k):return len(set(x[k] for x in rows))==len(rows)
if __name__=='__main__':print(json.dumps([analyze(Path(f))for f in sys.argv[1:]],ensure_ascii=False,indent=2))
