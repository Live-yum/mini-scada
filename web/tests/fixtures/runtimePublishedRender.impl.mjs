// Use actual published API data and the production model/draw adapter. The
// lightweight engine captures drawing commands without claiming browser output.
import assert from 'node:assert/strict'
import {buildSceneModel} from '../../src/shared/scene/model/sceneModel'
import {drawScene} from '../../src/shared/scene/renderer/sceneCanvas'
let source='';for await(const chunk of process.stdin)source+=chunk
const input=JSON.parse(source)
class Shape {constructor(props){this.props=props}setTransform(matrix){this.matrix=matrix}add(item){(this.children??=[]).push(item)}}
class Rect extends Shape {} class Ellipse extends Shape {} class Text extends Shape {} class Line extends Shape {} class Group extends Shape {}
const engine={Rect,Ellipse,Text,Line,Group}
function render(values){const model=buildSceneModel(input.scene,Object.fromEntries(values.items.map(x=>[x.pointId,x])),true);assert.ok(model);const target={children:[],add(x){this.children.push(x)}};drawScene(target,engine,model,1);return {model,target}}
const rect=x=>x.target.children.some(s=>s instanceof Rect&&s.props.width===37&&s.props.height===23)
const no=render(input.goodFalse);assert.equal(rect(no),false);assert.ok(!no.model.issues.includes('可见性质量不可靠'))
const yes=render(input.goodTrue);assert.equal(rect(yes),true);assert.deepEqual(yes.target.children[0].matrix,{a:1,b:0,c:0,d:1,e:5,f:5})
const bad=render(input.bad);assert.equal(rect(bad),true);assert.ok(bad.model.issues.includes('可见性质量不可靠'))
