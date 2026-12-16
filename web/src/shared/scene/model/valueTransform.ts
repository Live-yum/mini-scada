import {parse} from 'acorn'
import type {SceneSample} from './compileScene'

type Scalar = string|number|boolean|null
type Scope = Map<string, Scalar>
type Expr = (scope:Scope)=>Scalar
type Statement = (scope:Scope)=>Scalar|undefined
export const transformInputs = {
 value:'测点值；仅可在本次转换内赋值',
 quality:'原始质量码：好 192、不确定 64、坏 0（只读）',
 timestamp:'原始采集接收时间（只读）',
} as const
export const transformDataFields = {
 id:'图元标识', type:'图元类型', pointId:'测点标识',
 quality:'原始质量状态', value:'原始测点值', timestamp:'原始采集接收时间',
} as const
export const transformScalarFunctions = {
 Number:'转换为有限数值', String:'转换为文本', Boolean:'转换为布尔值',
} as const
const hasOwn=(record:object,key:string)=>Object.hasOwn(record,key)
const math = new Map<string,(...args:number[])=>number>(Object.entries({
 abs:Math.abs, round:Math.round, floor:Math.floor, ceil:Math.ceil, trunc:Math.trunc,
 max:Math.max, min:Math.min, pow:Math.pow, sqrt:Math.sqrt, sin:Math.sin, cos:Math.cos
}))
export const transformMathFunctions = Object.freeze([...math.keys()])
type Range = {start:number;end:number}
export class TransformDiagnostic extends Error {
 constructor(message:string,readonly from:number,readonly to:number){super(message)}
}
function invalid(reason:string,{start,end}:Range):never {throw new TransformDiagnostic(reason,start,end)}
function fail(reason:string):never {throw Error(reason)}
function scalar(v:unknown):Scalar {
 if(v===null||typeof v==='boolean'||(typeof v==='number'&&Number.isFinite(v))||(typeof v==='string'&&v.length<=4096))return v
 return fail('转换结果必须是有限数值、布尔值或短文本')
}
// Only primitive operations are compiled. Source identifiers never resolve to host objects.
export function compileTransform(source:string){
 if(typeof source!=='string'||!source.trim()||source.length>4096)
  invalid('请输入不超过 4096 字符的转换脚本',{start:0,end:Math.min(1,source?.length??0)})
 const tree=(()=>{
  try{return parse(source,{ecmaVersion:2022,allowReturnOutsideFunction:true})}
  catch(e){
   const start=e instanceof SyntaxError && 'pos' in e && typeof e.pos==='number'?e.pos:0
   return invalid('语法无效，请检查该处的运算符、括号或表达式',{start,end:Math.min(source.length,start+1)})
  }
 })()
 const names=new Set(Object.keys(transformInputs))
 const writable=new Set<string>(['value'])
 let remaining=512
 function check(depth:number,n:Range){if(--remaining<0||depth>40)invalid('脚本过于复杂',n)}
 function expression(n:any,d=0):Expr{
  check(d,n)
  const expr=(node:any)=>expression(node,d+1)
  if(n.type==='Literal'){const v=scalar(n.value);return ()=>v}
  if(n.type==='Identifier'){
   if(names.has(n.name))return s=>s.get(n.name)??null
   return invalid('不支持此变量；请使用输入变量或先声明局部变量',n)
  }
  if(n.type==='MemberExpression'&&!n.computed&&n.object.name==='data'&&hasOwn(transformDataFields,n.property.name))
   return s=>s.get('data.'+n.property.name)??null
  if(n.type==='ConditionalExpression'){
   const test=expr(n.test),yes=expr(n.consequent),no=expr(n.alternate)
   return s=>test(s)?yes(s):no(s)
  }
  if(n.type==='UnaryExpression'){
   const v=expr(n.argument)
   if(n.operator==='!')return s=>!v(s)
   if(n.operator==='+'||n.operator==='-')return s=>scalar(Number(v(s))*(n.operator==='-'?-1:1))
  }
  if(n.type==='BinaryExpression'||n.type==='LogicalExpression'){
   const l=expr(n.left),r=expr(n.right)
   if(n.operator==='&&')return s=>l(s)&&r(s)
   if(n.operator==='||')return s=>l(s)||r(s)
   if(n.operator==='??')return s=>l(s)??r(s)
   const ops=new Map<string,(a:any,b:any)=>unknown>([
    ['+',(a,b)=>a+b],['-',(a,b)=>a-b],['*',(a,b)=>a*b],['/',(a,b)=>a/b],['%',(a,b)=>a%b],['**',(a,b)=>a**b],
    ['===',(a,b)=>a===b],['!==',(a,b)=>a!==b],['==',(a,b)=>a==b],['!=',(a,b)=>a!=b],
    ['>',(a,b)=>a>b],['<',(a,b)=>a<b],['>=',(a,b)=>a>=b],['<=',(a,b)=>a<=b]
   ])
   const op=ops.get(n.operator)
   if(op)return s=>scalar(op(l(s),r(s)))
  }
  if(n.type==='CallExpression'){
   const args:Expr[]=n.arguments.map(expr),c=n.callee
   if(c.type==='Identifier'&&args.length===1){
    if(c.name==='String')return s=>String(args[0](s))
    if(c.name==='Number')return s=>scalar(Number(args[0](s)))
    if(c.name==='Boolean')return s=>Boolean(args[0](s))
   }
   if(c.type==='MemberExpression'&&!c.computed){
    const fn=math.get(c.property.name)
    if(fn&&c.object.name==='Math')return s=>scalar(fn(...args.map(v=>Number(v(s)))))
    if(c.property.name==='toFixed'&&args.length<=1){
     const v=expr(c.object)
     return s=>{const x=Number(v(s)),p=Number(args[0]?.(s)??0)
      if(!Number.isFinite(x)||!Number.isInteger(p)||p<0||p>20)fail('请检查数值和小数位数')
      return x.toFixed(p)}
    }
   }
  }
  return invalid('不支持该表达式；请使用允许的运算或函数',n)
 }
 function statement(n:any,d=0):Statement{
  check(d,n)
  if(n.type==='ReturnStatement'&&n.argument)return expression(n.argument)
  if(n.type==='EmptyStatement')return ()=>undefined
  if(n.type==='VariableDeclaration'&&n.declarations.length===1){
   const {id,init}=n.declarations[0]
   if(!init||id.type!=='Identifier'||names.has(id.name)||['data','Math'].includes(id.name)||hasOwn(transformScalarFunctions,id.name))
    invalid('请声明一个新变量并提供初值',n)
   const v=expression(init); names.add(id.name)
   if(n.kind!=='const')writable.add(id.name)
   return s=>{s.set(id.name,v(s));return undefined}
  }
  if(n.type==='ExpressionStatement'&&n.expression.type==='AssignmentExpression'){
   const assignment=n.expression
   check(d+1,assignment)
   const target=assignment.left
   if(assignment.operator!=='='||target.type!=='Identifier'||!writable.has(target.name))
    return invalid('只能用 = 给 value 或已声明的可写局部变量赋值；质量、时间和 data 均为只读',assignment)
   const v=expression(assignment.right,d+1)
   return s=>{s.set(target.name,v(s));return undefined}
  }
  if(n.type==='IfStatement'){
   const test=expression(n.test),yes=statement(n.consequent,d+1),no=n.alternate?statement(n.alternate,d+1):undefined
   return s=>test(s)?yes(s):no?.(s)
  }
  if(n.type==='BlockStatement'||n.type==='Program'){
   const outer=new Set(names)
   const steps:Statement[]=n.body.map((item:any)=>statement(item,d+1))
   for(const name of names)if(!outer.has(name)){names.delete(name);writable.delete(name)}
   return s=>{for(const step of steps){const v=step(s);if(v!==undefined)return v}}
  }
  return invalid('仅支持变量声明、简单赋值、if 判断和 return 表达式',n)
 }
 const run=statement(tree)
 if(!tree.body.some(n=>n.type==='ReturnStatement'||n.type==='IfStatement'))invalid('请用 return 返回转换结果',{start:source.length,end:source.length})
 return (sample:SceneSample & {receivedTime?:string},pointId:string,id:string,type:string)=>{
  const value=scalar(sample.value),quality=sample.quality==='good'?192:sample.quality==='uncertain'?64:0
  const timestamp=scalar(sample.receivedTime??'')
  const result=run(new Map<string,Scalar>([['value',value],['quality',quality],['timestamp',timestamp],['data.id',id],['data.type',type],['data.pointId',pointId],['data.value',value],['data.timestamp',timestamp],['data.quality',sample.quality]]))
  if(result===undefined)fail('当前分支未返回结果')
  return result
 }
}
