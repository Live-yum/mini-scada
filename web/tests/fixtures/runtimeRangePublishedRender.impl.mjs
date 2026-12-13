// Consume the actual authenticated published scene and value responses.
import assert from 'node:assert/strict'
import {buildSceneModel} from '../../src/shared/scene/model/sceneModel'
import {drawScene} from '../../src/shared/scene/renderer/sceneCanvas'
let source='';for await(const chunk of process.stdin)source+=chunk
const input=JSON.parse(source)
class Shape {constructor(props){this.props=props}setTransform(matrix){this.matrix=matrix}add(item){(this.children??=[]).push(item)}}
class Rect extends Shape {} class Ellipse extends Shape {} class Text extends Shape {} class Line extends Shape {} class Group extends Shape {}
const engine={Rect,Ellipse,Text,Line,Group}
for(const [values,expected] of [[input.overlap,'#ff0000'],[input.next,'#00ff00'],[input.outside,'#ffffff'],[input.bad,'#777777'],[input.stale,'#777777']]){
 const model=buildSceneModel(input.scene,Object.fromEntries(values.items.map(x=>[x.pointId,x])),true)
 const target={children:[],add(item){this.children.push(item)}};drawScene(target,engine,model,1)
 const rect=width=>target.children.find(item=>item instanceof Rect&&item.props.width===width)?.props.fill
 assert.equal(rect(37),expected);assert.equal(rect(38),'#654321')
 assert.ok(model.issues.includes('存在未支持的颜色绑定'))
 if(values===input.bad||values===input.stale)assert.ok(model.issues.includes('颜色质量不可靠'))
}
