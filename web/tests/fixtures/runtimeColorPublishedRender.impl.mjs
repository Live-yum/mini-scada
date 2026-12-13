// Verify actual published API results via the production model and draw adapter.
import assert from 'node:assert/strict'
import {buildSceneModel} from '../../src/shared/scene/model/sceneModel'
import {drawScene} from '../../src/shared/scene/renderer/sceneCanvas'
let source='';for await(const chunk of process.stdin)source+=chunk
const input=JSON.parse(source)
class Shape {constructor(props){this.props=props}setTransform(matrix){this.matrix=matrix}add(item){(this.children??=[]).push(item)}}
class Rect extends Shape {} class Ellipse extends Shape {} class Text extends Shape {} class Line extends Shape {} class Group extends Shape {}
const engine={Rect,Ellipse,Text,Line,Group}
for(const [values,expected] of [[input.goodTrue,'#ff0000'],[input.goodFalse,'#00ff00'],[input.bad,'#123456']]){
 const model=buildSceneModel(input.scene,Object.fromEntries(values.items.map(x=>[x.pointId,x])),true);assert.ok(model)
 const target={children:[],add(x){this.children.push(x)}};drawScene(target,engine,model,1)
 const shape=w=>target.children.find(x=>x instanceof Rect&&x.props.width===w)
 assert.equal(shape(37).props.fill,expected);assert.equal(shape(38).props.fill,'#654321')
 assert.ok(model.issues.includes('存在未支持的颜色绑定'));if(values===input.bad)assert.ok(model.issues.includes('颜色质量不可靠'))
}
