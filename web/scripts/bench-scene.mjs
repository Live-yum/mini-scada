// Mini SCADA Phase 5 前端渲染基线：Node 端纯函数增量更新耗时。
//
// 重要限制：本脚本用桩 engine/target 直接调用
// web/src/shared/scene/renderer/sceneCanvas.ts 的 applySceneModel，衡量的是
// “已构建好的场景模型 -> 节点属性写入”的纯 JS 成本；没有 Leafer 画布，也没有
// 浏览器布局/合成/光栅化，因此 **不代表浏览器帧率**，不能外推到真实设备。
// 它只用于同一台机器、同一桩环境下优化前后的相对对比。
//
// 场景：5000 图元（rect 3000 / text 1000 / polyline 800 / ellipse 200）。
// 预构建两个模型 A/B：图元 id、类型、几何尺寸、矩阵完全一致，仅数据绑定结果
// 不同（填充色、文本内容、折线轨迹点），因此 100 次更新全部走 updateNode 的
// 增量路径（无新增/删除/重建）。
//
// 运行：node web/scripts/bench-scene.mjs
// 输出：平均 / p50 / p95 / min / max 毫秒、节点数，并校验节点身份守恒。
// 无第三方依赖。

import {performance} from 'node:perf_hooks'
import os from 'node:os'
import { bundleImport } from './lib/bundleImport.mjs'

// 场景模块已迁移为 TypeScript，node 不能直接 import：用 esbuild 打包成临时 ESM 后
// 动态加载模块命名空间（绘制口径与迁移前完全相同）。
const {applySceneModel, createSceneState} = await bundleImport('../src/shared/scene/renderer/sceneCanvas.ts')

const ITERATIONS = 100
const WARMUP = 10

// ---- 与 web/tests/sceneCanvasIncremental.test.mjs 同形状的桩 engine/target ----
class StubShape {
  constructor(props) { this.props = props || {}; this.events = {}; this.children = [] }
  setTransform(matrix) { this.matrix = matrix }
  add(item) { this.children.push(item) }
  on(name, fn) { this.events[name] = fn }
}
class Rect extends StubShape {}
class Ellipse extends StubShape {}
class Text extends StubShape {}
class Line extends StubShape {}
class Group extends StubShape {}
class Image extends StubShape {}
const engine = {Rect, Ellipse, Text, Line, Group, Image, PointerEvent: {TAP: 'tap'}}
function createTarget() {
  return {children: [], add(item) { this.children.push(item) }, remove(item) {
    const index = this.children.indexOf(item)
    if (index >= 0) this.children.splice(index, 1)
  }}
}

// ---- 5000 图元模型：仅数据字段随 variant 变化 ----
const RECTS = 3000, TEXTS = 1000, LINES = 800, ELLIPSES = 200

// 与生产渲染器 shapeSpec 读取的字段保持一致；level:null 表示非液位矩形。
function baseShape(id, type, x, y, geometry, style) {
  return {
    id, type, visible: true,
    geometry, style,
    matrix: [1, 0, 0, 1, x, y],
    pointId: '', navigateTarget: '', backAction: false, historyAction: false,
    dblAction: null, popupAction: false,
    rotation: 0, pivot: [0.5, 0.5],
    level: null, blink: false, flow: false
  }
}

function buildModel(variant) {
  const shapes = []
  for (let i = 0; i < RECTS; i++) {
    const x = (i % 100) * 10, y = Math.floor(i / 100) * 10
    shapes.push(baseShape(`r${i}`, 'rect', x, y, {width: 8, height: 6},
      {fill: variant === 'a' ? '#ff0000' : '#00ff00', stroke: '#445566', strokeWidth: 2, opacity: 1}))
  }
  for (let i = 0; i < TEXTS; i++) {
    const x = (i % 100) * 10, y = 320 + Math.floor(i / 100) * 10
    shapes.push(baseShape(`t${i}`, 'text', x, y, {width: 60, height: 16, text: String(i + (variant === 'a' ? 0 : 1))},
      {fill: '#111111', fontSize: 12, fontFamily: 'sans-serif'}))
  }
  for (let i = 0; i < LINES; i++) {
    const x = (i % 100) * 10, y = 480 + Math.floor(i / 100) * 10
    const dy = variant === 'a' ? 10 : 11
    shapes.push(baseShape(`l${i}`, 'polyline', x, y,
      {closed: false, points: [{x: 0, y: 0}, {x: 20, y: dy}]},
      {stroke: '#123456', strokeWidth: 1}))
  }
  for (let i = 0; i < ELLIPSES; i++) {
    const x = (i % 20) * 10, y = 640 + Math.floor(i / 20) * 10
    shapes.push(baseShape(`e${i}`, 'ellipse', x, y, {width: 8, height: 8},
      {fill: variant === 'a' ? '#334455' : '#556677', stroke: '#8899aa', strokeWidth: 1}))
  }
  return {shapes}
}

function percentile(sorted, p) {
  // 最近秩法（nearest-rank）：p95 = 第 ceil(0.95*n) 小值，便于跨版本复现。
  const rank = Math.max(1, Math.ceil((p / 100) * sorted.length))
  return sorted[rank - 1]
}

function main() {
  const modelA = buildModel('a'), modelB = buildModel('b')
  const totalShapes = modelA.shapes.length
  const target = createTarget(), state = createSceneState()
  const noop = () => {}

  // 初始构建（计时外）：创建全部节点，之后只走数据更新路径。
  applySceneModel(target, engine, modelA, 1, noop, {}, state)
  const identity = target.children.slice()
  const nodes = state.nodes.size, children = target.children.length

  // 预热：交替应用 A/B，避免首次 JIT 与 map 扩容混入测量。
  for (let i = 0; i < WARMUP; i++) applySceneModel(target, engine, i % 2 === 0 ? modelA : modelB, 1, noop, {}, state)

  const durations = new Array(ITERATIONS)
  for (let i = 0; i < ITERATIONS; i++) {
    const model = i % 2 === 0 ? modelA : modelB
    const started = performance.now()
    applySceneModel(target, engine, model, 1, noop, {}, state)
    durations[i] = performance.now() - started
  }

  const sorted = durations.slice().sort((a, b) => a - b)
  const total = durations.reduce((sum, value) => sum + value, 0)
  const average = total / ITERATIONS

  // 校验：节点数不变、节点身份保持、数据属性确实写入（最后一次应用的是 modelB）。
  const identityStable = children === target.children.length &&
    identity.every((node, index) => target.children[index] === node)
  const dataApplied = target.children[0].props.fill === modelB.shapes[0].style.fill &&
    target.children[RECTS].props.text === modelB.shapes[RECTS].geometry.text

  console.log('== mini-scada scene incremental update baseline ==')
  console.log(`node             : ${process.version} (${process.platform} ${process.arch})`)
  console.log(`cpu              : ${(os.cpus()[0] || {}).model || 'unknown'}`)
  console.log('module           : web/src/shared/scene/renderer/sceneCanvas.ts applySceneModel')
  console.log(`shapes           : ${totalShapes} (rect=${RECTS} text=${TEXTS} polyline=${LINES} ellipse=${ELLIPSES})`)
  console.log(`iterations       : ${ITERATIONS} (warmup ${WARMUP}), data-only props, same ids/types/geometry`)
  console.log(`state.nodes      : ${nodes}`)
  console.log(`target.children  : ${children}`)
  console.log(`identity stable  : ${identityStable}`)
  console.log(`data applied     : ${dataApplied}`)
  console.log(`avg_ms           : ${average.toFixed(3)}`)
  console.log(`p50_ms           : ${percentile(sorted, 50).toFixed(3)}`)
  console.log(`p95_ms           : ${percentile(sorted, 95).toFixed(3)}`)
  console.log(`min_ms           : ${sorted[0].toFixed(3)}`)
  console.log(`max_ms           : ${sorted[sorted.length - 1].toFixed(3)}`)
  console.log(`total_ms         : ${total.toFixed(3)}`)
  console.log('note             : Node pure-function baseline with stub engine; NOT browser frame rate.')
  console.log('json             : ' + JSON.stringify({
    node: process.version, platform: `${process.platform} ${process.arch}`, shapes: totalShapes,
    iterations: ITERATIONS, avgMs: +average.toFixed(3), p50Ms: +percentile(sorted, 50).toFixed(3),
    p95Ms: +percentile(sorted, 95).toFixed(3), minMs: +sorted[0].toFixed(3),
    maxMs: +sorted[sorted.length - 1].toFixed(3), nodes, children, identityStable, dataApplied
  }))

  if (nodes !== totalShapes || children !== totalShapes || !identityStable || !dataApplied) {
    console.error('baseline validation failed: node identity/数据写入不符合增量更新预期')
    process.exitCode = 2
  }
}

main()
