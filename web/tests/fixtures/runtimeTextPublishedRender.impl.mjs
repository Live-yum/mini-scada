// Consume the actual authenticated published scene and value responses.
import assert from 'node:assert/strict'
import {buildSceneModel} from '../../src/shared/scene/model/sceneModel'
import {drawScene} from '../../src/shared/scene/renderer/sceneCanvas'
let source='';for await(const chunk of process.stdin)source+=chunk
const input=JSON.parse(source)
class Shape {constructor(props){this.props=props}setTransform(matrix){this.matrix=matrix}add(item){(this.children??=[]).push(item)}}
class Rect extends Shape {} class Ellipse extends Shape {} class Text extends Shape {} class Line extends Shape {} class Group extends Shape {}
const engine={Rect,Ellipse,Text,Line,Group}
for(const [values,number,enumeration] of [[input.good,'1.25 MPa','运行'],[input.bad,'—','—'],[input.stale,'—','—']]){
 const model=buildSceneModel(input.scene,Object.fromEntries(values.items.map(x=>[x.pointId,x])),true)
 const target={children:[],add(item){this.children.push(item)}};drawScene(target,engine,model,1)
 const text=size=>target.children.find(item=>item instanceof Text&&item.props.fontSize===size)?.props.text
 assert.equal(text(17),number);assert.equal(text(18),enumeration);assert.equal(text(19),'—')
 assert.ok(model.issues.includes('存在未支持的文本绑定'))
 if(values!==input.good)assert.ok(model.issues.includes('文本质量不可靠'))
}
