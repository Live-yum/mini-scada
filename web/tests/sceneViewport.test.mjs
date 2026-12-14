import { test } from 'vitest'
import assert from 'node:assert/strict'
import {MAX_ZOOM, MIN_ZOOM, clampZoom, dragScroll, pinchZoom, touchDistance, zoomStep} from '../src/shared/scene/model/sceneViewport'
import {canvasPixelRatio,layoutSceneViewport,readViewportSettings} from '../src/shared/scene/model/sceneViewport'

test('a drawing keeps its configured fit, centering, crop and scroll behavior',()=>{
  const defaults=readViewportSettings({})
  assert.deepEqual(defaults,{fit:'contain',align:'center',overflow:'auto'})
  const native=readViewportSettings({fit:'none',align:'top-left',overflow:'auto'})
  assert.deepEqual(layoutSceneViewport(1916,976,1366,768,native),{scale:1,width:1916,height:976,left:0,top:0})
  const contain=readViewportSettings({fit:'contain',align:'center',overflow:'auto'})
  const fit=layoutSceneViewport(800,600,1920,1080,contain)
  assert.deepEqual(fit,{scale:1.8,width:1440,height:1080,left:240,top:0})
  const portrait=layoutSceneViewport(800,600,768,1024,contain)
  assert.equal(portrait.scale,0.96)
  assert.equal(portrait.left,0)
  assert.equal(portrait.top,224)
  const cover=layoutSceneViewport(800,600,1920,1080,{fit:'cover',align:'center',overflow:'hidden'})
  assert.deepEqual(cover,{scale:2.4,width:1920,height:1440,left:0,top:-180})
  const scrollableCover=layoutSceneViewport(800,600,1920,1080,{fit:'cover',align:'center',overflow:'auto'})
  assert.equal(scrollableCover.top,0,'oversized scrolling content must retain its origin')
  assert.equal(layoutSceneViewport(800,600,1920,1080,{...native,fit:'width'}).height,1440)
  assert.equal(layoutSceneViewport(800,600,1920,1080,{...native,fit:'height'}).width,1440)
})

test('fit can scale below the gesture minimum without clipping a large drawing',()=>{
  const settings=readViewportSettings({fit:'contain',align:'center'})
  const layout=layoutSceneViewport(4000,2000,390,844,settings)
  assert.equal(layout.width,390)
  assert.equal(layout.height,195)
  assert.equal(layout.scale,0.0975)
  assert.equal(layoutSceneViewport(0,600,1366,768,settings).width,0)
})

test('zoom values are clamped and stepped', () => {
  assert.equal(clampZoom(NaN), 1)
  assert.equal(clampZoom(0.01), MIN_ZOOM)
  assert.equal(clampZoom(99), MAX_ZOOM)
  assert.equal(zoomStep(1, 1), 1.25)
  assert.equal(zoomStep(1, -1), 0.8)
  assert.equal(zoomStep(MAX_ZOOM, 1), MAX_ZOOM)
  assert.equal(zoomStep(1, 0), 1)
})

test('pinch scales from the start distance', () => {
  assert.equal(pinchZoom(100, 200, 1), 2)
  assert.equal(pinchZoom(100, 50, 1), 0.5)
  assert.equal(pinchZoom(0, 50, 1), 1)
  assert.equal(pinchZoom(100, 10000, 1), MAX_ZOOM)
  assert.equal(pinchZoom(100, 10000, 1, 0.5, 2), 2)
  assert.equal(touchDistance({clientX: 0, clientY: 0}, {clientX: 3, clientY: 4}), 5)
  assert.equal(touchDistance(null, {clientX: 1, clientY: 1}), 0)
})

test('dragScroll pans an overflow container and clamps to zero', () => {
  assert.deepEqual(dragScroll(120, 80, 10, 10, 30, 40), {left: 100, top: 50})
  assert.deepEqual(dragScroll(10, 10, 0, 0, 100, 100), {left: 0, top: 0})
  assert.equal(dragScroll(1, 2, 3, 4, NaN, 6), null)
})

test('high DPI zoom keeps the logical extent within the backing-store budget',()=>{
  assert.equal(canvasPixelRatio(1920,1080,2),2)
  assert.equal(canvasPixelRatio(8192,512,3),2)
  for(const [width,height] of [[7680,4320],[15360,8640],[32513,720],[5721,4095]]){
    const ratio=canvasPixelRatio(width,height,2)
    const w=Math.ceil(width*ratio),h=Math.ceil(height*ratio)
    assert.ok(ratio>0 && ratio<2)
    assert.ok(w<=16384 && h<=16384 && w*h<=64_000_000)
  }
  assert.throws(()=>canvasPixelRatio(NaN,1080,1),RangeError)
})

test('runtime zoom admits tiny and extreme scales while keeping the raster bounded',async()=>{
 const {VIEW_MIN_ZOOM:min,VIEW_MAX_ZOOM:max,wheelZoom,rasterWindow}=await import('../src/shared/scene/model/sceneViewport')
 const settings=readViewportSettings({})
 for(const zoom of [min,.02,8,100,max]){
  const layout=layoutSceneViewport(1600,900,1600,900,settings,zoom)
  assert.equal(layout.scale,zoom)
  const tile=rasterWindow(layout.width,layout.height,1600,900,layout.width/2,layout.height/2)
  assert.ok(tile.width<=1984&&tile.height<=1284)
 }
 assert.equal(wheelZoom(max,-100,0,min,max),max)
 assert.equal(zoomStep(min,-1,min,max),min)
 assert.equal(pinchZoom(1,1000,1,min,max),max)
 assert.ok(wheelZoom(4,-100,0,min,max)>4)
 assert.ok(wheelZoom(.25,100,0,min,max)<.25)
})
