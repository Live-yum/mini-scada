import {snippetCompletion,type Completion,type CompletionSource} from '@codemirror/autocomplete'
import {syntaxTree} from '@codemirror/language'
import {
 transformDataFields,transformInputs,transformMathFunctions,transformScalarFunctions,
} from '../../../../shared/scene/model/valueTransform'

const words=(entries:Record<string,string>,type:string):Completion[]=>
 Object.entries(entries).map(([label,detail])=>({label,detail,type}))
const numeric=(label:string,detail:string)=>snippetCompletion(label+'(${})',{label,detail,type:'function'})
const identifiers:Completion[]=[
 ...words(transformInputs,'variable'),
 {label:'data',detail:'只读的图元和原始测点信息',type:'namespace'},
 {label:'Math',detail:'受支持的数学函数',type:'namespace'},
 ...Object.entries(transformScalarFunctions).map(([label,detail])=>numeric(label,detail)),
 ...['true','false','null'].map(label=>({label,type:'constant'})),
]
const statements:Completion[]=[
 {label:'return',apply:'return ',detail:'返回转换结果',type:'keyword'},
 snippetCompletion('if (${条件}) {\n\treturn ${结果};\n}',{label:'if',detail:'按条件返回',type:'keyword'}),
 ...['const','let'].map(label=>({label,apply:label+' ',detail:'声明并初始化局部变量',type:'keyword'})),
]
const math=transformMathFunctions.map(label=>numeric(label,'数学函数'))
const data=words(transformDataFields,'property')
const methods=[numeric('toFixed','按指定位数返回小数文本')]

// The JavaScript mode supplies tolerant syntax highlighting, not language or
// execution authority. Only interpreter-supported names are offered.
export const completeTransform:CompletionSource=context=>{
 const {state,pos,explicit}=context
 const tree=syntaxTree(state)
 const node=tree.resolveInner(pos,-1)
 for(let n:typeof node|null=node;n;n=n.parent){
  if(/Comment|String|RegExp|TemplateString/.test(n.name)
     && !(pos===n.to && /String|RegExp/.test(n.name) && /^(['"`\/]).+\1$/s.test(state.sliceDoc(n.from,n.to))))
   return null
 }
 const word=context.matchBefore(/[$\w]+/)
 const from=word?.from??pos
 const member=state.sliceDoc(Math.max(0,from-100),from).match(/(?:^|[^$\w.])([$\w]+)\.\s*$/)
 const dotted=/\.\s*$/.test(state.sliceDoc(Math.max(0,from-30),from))
 if(!explicit&&!word&&!dotted)return null
 const to=pos+(state.sliceDoc(pos,Math.min(state.doc.length,pos+100)).match(/^[$\w]+/)?.[0].length??0)
 if(dotted)return {from,to,options:member?.[1]==='Math'?math:member?.[1]==='data'?data:methods,validFor:/^[$\w]*$/}

 const locals:Completion[]=[]
 for(let scope:typeof node|null=node;scope;scope=scope.parent){
  if(scope.name!=='Script'&&scope.name!=='Block')continue
  for(let entry=scope.firstChild;entry&&entry.to<=from;entry=entry.nextSibling){
   if(entry.name!=='VariableDeclaration')continue
   const name=entry.getChild('VariableDefinition')
   if(name&&!locals.some(option=>option.label===state.sliceDoc(name.from,name.to)))
    locals.push({label:state.sliceDoc(name.from,name.to),detail:'局部变量',type:'variable',boost:1})
  }
 }
 const before=state.sliceDoc(state.doc.lineAt(from).from,from)
 const atStatement=!before.trim()||/[;{}]\s*$/.test(before)
 return {from,to,options:[...locals,...identifiers,...(atStatement?statements:[])],validFor:/^[$\w]*$/}
}
