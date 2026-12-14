import {parse} from 'acorn'
import type {SceneSample} from './compileScene'

type Scalar = string|number|boolean|null
type Scope = Map<string, Scalar>
type Expr = (scope:Scope)=>Scalar
type Statement = (scope:Scope)=>Scalar|undefined
const math = new Map<string,(...args:number[])=>number>(Object.entries({
 abs:Math.abs, round:Math.round, floor:Math.floor, ceil:Math.ceil, trunc:Math.trunc,
 max:Math.max, min:Math.min, pow:Math.pow, sqrt:Math.sqrt, sin:Math.sin, cos:Math.cos
}))
function fail(reason:string):never {throw Error(reason)}
function scalar(v:unknown):Scalar {
 if(v===null||typeof v==='boolean'||(typeof v==='number'&&Number.isFinite(v))||(typeof v==='string'&&v.length<=4096))return v
 return fail('转换结果必须是有限数值、布尔值或短文本')
}
// Only primitive operations are compiled. Source identifiers never resolve to host objects.
export function compileTransform(source:string){
 if(typeof source!=='string'||!source.trim()||source.length>4096)fail('请输入不超过 4096 字符的转换脚本')
 const tree=parse(source,{ecmaVersion:2022,allowReturnOutsideFunction:true})
 const names=new Set(['value','quality','timestamp'])
 let remaining=512
 function check(depth:number){if(--remaining<0||depth>40)fail('脚本过于复杂')}
 function expression(n:any,d=0):Expr{
  check(d)
  const expr=(node:any)=>expression(node,d+1)
  if(n.type==='Literal'){const v=scalar(n.value);return ()=>v}
  if(n.type==='Identifier'&&names.has(n.name))return s=>s.get(n.name)??null
  if(n.type==='MemberExpression'&&!n.computed&&n.object.name==='data'&&['id','type','pointId','quality','value','timestamp'].includes(n.property.name))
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
  return fail('不支持该表达式 '+source.slice(n.start,n.end).slice(0,40))
 }
 function statement(n:any,d=0):Statement{
  check(d)
  if(n.type==='ReturnStatement'&&n.argument)return expression(n.argument)
  if(n.type==='EmptyStatement')return ()=>undefined
  if(n.type==='VariableDeclaration'&&n.declarations.length===1){
   const {id,init}=n.declarations[0]
   if(!init||id.type!=='Identifier'||names.has(id.name)||['data','Math','Number','String','Boolean'].includes(id.name))fail('请检查变量声明')
   const v=expression(init); names.add(id.name)
   return s=>{s.set(id.name,v(s));return undefined}
  }
  if(n.type==='IfStatement'){
   const test=expression(n.test),yes=statement(n.consequent,d+1),no=n.alternate?statement(n.alternate,d+1):undefined
   return s=>test(s)?yes(s):no?.(s)
  }
  if(n.type==='BlockStatement'||n.type==='Program'){
   const outer=new Set(names)
   const steps:Statement[]=n.body.map((item:any)=>statement(item,d+1))
   for(const name of names)if(!outer.has(name))names.delete(name)
   return s=>{for(const step of steps){const v=step(s);if(v!==undefined)return v}}
  }
  return fail('仅支持变量声明、if 判断和 return 表达式')
 }
 const run=statement(tree)
 if(!tree.body.some(n=>n.type==='ReturnStatement'||n.type==='IfStatement'))fail('请用 return 返回转换结果')
 return (sample:SceneSample & {receivedTime?:string},pointId:string,id:string,type:string)=>{
  const value=scalar(sample.value),quality=sample.quality==='good'?192:sample.quality==='uncertain'?64:0
  const timestamp=scalar(sample.receivedTime??'')
  const result=run(new Map<string,Scalar>([['value',value],['quality',quality],['timestamp',timestamp],['data.id',id],['data.type',type],['data.pointId',pointId],['data.value',value],['data.timestamp',timestamp],['data.quality',sample.quality]]))
  if(result===undefined)fail('当前分支未返回结果')
  return result
 }
}
