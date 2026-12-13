import {createSceneMotionPolicy} from './sceneMotionPolicy'
import { DEFAULT_PIPE_FLOW_APPEARANCE,pipeFlowMotion } from '../model/pipeFlow'
import { advanceFlow, blinkOpacity, type SceneState, type BlinkShape, type FlowShape } from './sceneCanvas'

// One controller per surface. Data patches update affected retained nodes
// without restarting either clock. Hidden/reduced-motion surfaces run no clock.
export function createSceneAnimations(motion=createSceneMotionPolicy()) {
  let blinkTimer: ReturnType<typeof setInterval> | undefined
  let flowTimer: ReturnType<typeof setInterval> | undefined
  let flowInterval = 120
  let blinkState: BlinkShape[] = []
  let flowState: FlowShape[] = []
  let blinkOn = true
  let releasePolicy:(()=>void)|undefined

  function pauseBlink() {
    if (blinkTimer !== undefined) clearInterval(blinkTimer)
    blinkTimer = undefined
  }
  function pauseFlow() {
    if (flowTimer !== undefined) clearInterval(flowTimer)
    flowTimer = undefined
  }
  function paintBlink(item: BlinkShape) {
    const opacity = blinkOpacity(item.opacity, motion.reduced || blinkOn)
    if (item.shape.opacity !== opacity) item.shape.opacity = opacity
  }
  function paintFlow(item: FlowShape) {
    const offset = motion.reduced ? 0 : item.offset
    if (item.shape.dashOffset !== offset) item.shape.dashOffset = offset
  }
  function tickBlink() {
    if (motion.hidden || motion.reduced) return
    blinkOn = !blinkOn
    for (const item of blinkState) paintBlink(item)
  }
  function tickFlow() {
    if (motion.hidden || motion.reduced) return
    for (const item of flowState) {
      const {step,cycle}=pipeFlowMotion(item.appearance??DEFAULT_PIPE_FLOW_APPEARANCE,item.direction)
      item.offset = advanceFlow(item.offset,step*flowInterval/120,cycle)
      paintFlow(item)
    }
  }
  function reconcileTimers() {
    const running = !motion.hidden && !motion.reduced
    if (!blinkState.length) blinkOn = true
    if (!running || !blinkState.length) pauseBlink()
    else blinkTimer ??= setInterval(tickBlink, 500)
    if (!running || !flowState.length) pauseFlow()
    else {
      // At 4x, the legacy 120 ms increment jumps over a 12-pixel dash
      // period and can look stationary or backwards. Sample only opted-in
      // high speed surfaces faster; do not change old drawings' cadence.
      const interval=flowState.some(item=>(item.appearance?.rate??1)>1)?30:120
      if(interval!==flowInterval){pauseFlow();flowInterval=interval}
      flowTimer ??= setInterval(tickFlow,flowInterval)
    }
  }
  function onPolicyChange() {
    reconcileTimers()
    if (motion.hidden) return
    // A stopped blink must not strand an active shape in its dim phase.
    for (const item of blinkState) paintBlink(item)
    for (const item of flowState) paintFlow(item)
  }
  function observePolicy() { releasePolicy??=motion.subscribe(onPolicyChange) }
  function stopObservingPolicy() {
    releasePolicy?.()
    releasePolicy=undefined
  }
  function sync(state: SceneState, drawn: { blinkShapes: BlinkShape[], flowShapes: FlowShape[] }, changedIds: readonly string[] | null) {
    blinkState = drawn.blinkShapes
    flowState = drawn.flowShapes
    if (blinkState.length || flowState.length) observePolicy()
    else stopObservingPolicy()
    reconcileTimers()
    // Model updates write base styles. Restore enabled motion's current phase
    // (or the static reduced-motion state) without touching unrelated nodes.
    if (changedIds === null) {
      for (const item of blinkState) paintBlink(item)
      for (const item of flowState) paintFlow(item)
      return
    }
    for (const id of changedIds) {
      const blink = state.blink.get(id)
      const flow = state.flow.get(id)
      if (blink) paintBlink(blink)
      if (flow) paintFlow(flow)
    }
  }

  return { sync, stop() {
    pauseBlink()
    pauseFlow()
    stopObservingPolicy()
    blinkState=[];flowState=[];blinkOn=true
  } }
}
