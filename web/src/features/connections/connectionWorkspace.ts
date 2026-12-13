import {parseRoutePage,routeParam,validateSearchTerm} from './connectionsView'

export type ChannelTab = 'basic'|'points'|'realtime'|'logs'|'browse'|'status'
const channelTabs:readonly ChannelTab[] = ['basic','points','realtime','logs','browse','status']
const connectionID=/^[0-9a-f]{32}$/
export type ChannelReturn={id:string;tab:ChannelTab;treeQ:string;treePage:number;pointsQ:string;pointsPage:number}
export function channelTab(value:unknown):ChannelTab {
  const tab=routeParam(value)
  return channelTabs.includes(tab as ChannelTab)?tab as ChannelTab:'basic'
}
const term=(value:unknown):string=>{
  const result=validateSearchTerm(routeParam(value))
  return result.ok&&!result.term.includes('\0')?result.term:''
}
export const workspaceID=(value:unknown):string=>{
  const id=typeof value==='string'?value.trim():''
  return connectionID.test(id)?id:''
}
export function channelReturn(query:Record<string,unknown>):ChannelReturn|undefined{
  if(!['channelId','channelTab','treeQ','treePage','pointsQ','pointsPage'].some(key=>key in query))return undefined
  return {id:workspaceID(query.channelId),tab:channelTab(query.channelTab),treeQ:term(query.treeQ),
    treePage:parseRoutePage(query.treePage),pointsQ:term(query.pointsQ),pointsPage:parseRoutePage(query.pointsPage)}
}
export function channelQuery(value:ChannelReturn):Record<string,string>{
  return {
    ...(value.id?{channelId:value.id}:{}),
    ...(value.tab!=='basic'?{channelTab:value.tab}:{}),
    ...(value.treeQ?{treeQ:value.treeQ}:{}),...(value.treePage>1?{treePage:String(value.treePage)}:{}),
    ...(value.pointsQ?{pointsQ:value.pointsQ}:{}),...(value.pointsPage>1?{pointsPage:String(value.pointsPage)}:{}),
  }
}
export function channelReturnLink(context?:ChannelReturn){
  if(!context)return {path:'/connections'}
  const {channelId,...query}=channelQuery(context)
  return {path:channelId?'/connections/'+encodeURIComponent(channelId):'/connections',query}
}

const groupStorageKey = 'mini-scada.connections.folded-groups.v1'
export function readChannelGroups(storage:Pick<Storage,'getItem'>|undefined):Set<string>{
  try{
    const value:unknown=JSON.parse(storage?.getItem(groupStorageKey)||'[]')
    return new Set(Array.isArray(value)?value.filter((item):item is string=>typeof item==='string'&&item.length<=120).slice(-200):[])
  }catch{return new Set()}
}
export function writeChannelGroups(storage:Pick<Storage,'setItem'>|undefined,groups:ReadonlySet<string>){
  try{storage?.setItem(groupStorageKey,JSON.stringify([...groups].slice(-200)))}catch{/* optional browser preference */}
}
