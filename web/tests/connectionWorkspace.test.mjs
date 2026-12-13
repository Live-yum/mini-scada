import {expect,test} from 'vitest'
import {channelQuery,channelReturn,channelReturnLink,readChannelGroups,writeChannelGroups,workspaceID} from '../src/features/connections/connectionWorkspace'

test('device and point navigation roundtrip the app-owned channel context, not an arbitrary target',()=>{
 const id='b'.repeat(32)
 const state=channelReturn({channelId:id,channelTab:'points',treeQ:' 水站 ',treePage:'2',pointsQ:'流量',pointsPage:'3',returnTo:'https://other'})
 expect(state).toEqual({id,tab:'points',treeQ:'水站',treePage:2,pointsQ:'流量',pointsPage:3})
 expect(channelReturnLink(state)).toEqual({path:'/connections/'+id,query:{channelTab:'points',treeQ:'水站',treePage:'2',pointsQ:'流量',pointsPage:'3'}})
 expect(channelQuery(state).channelId).toBe(id)
 const invalid=channelReturn({channelId:'../../other',channelTab:'delete',treePage:'NaN',treeQ:'x'.repeat(300)})
 expect(channelReturnLink(invalid)).toEqual({path:'/connections',query:{}})
 expect(workspaceID([id,'another'])).toBe('')
})

test('collapsed groups are bounded and optional browser storage errors do not block the channel view',()=>{
 let saved=''
 const browser={getItem:()=>saved,setItem:(_key,value)=>{saved=value}}
 writeChannelGroups(browser,new Set(['A','B']))
 expect([...readChannelGroups(browser)]).toEqual(['A','B'])
 expect(readChannelGroups({getItem:()=>'{'}).size).toBe(0)
 writeChannelGroups({setItem(){throw Error('private mode')}},new Set(['A']))
 expect(readChannelGroups(undefined).size).toBe(0)
})
