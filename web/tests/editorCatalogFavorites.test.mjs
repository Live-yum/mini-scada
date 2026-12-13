import {test,expect} from 'vitest'
import {readCatalogFavorites,saveCatalogFavorites} from '../src/components/editor/editorCatalogFavorites'

test('favorite preferences retain unique known keys and round-trip locally',()=>{
 let value='["pump","__proto__","valve","pump",7]'
 const store={getItem:()=>value,setItem:(_key,next)=>{value=next}}
 const allowed=new Set(['pump','valve'])
 expect([...readCatalogFavorites(allowed,store)]).toEqual(['pump','valve'])
 saveCatalogFavorites(new Set(['valve']),store)
 expect(value).toBe('["valve"]')
})
test('blocked preferences and malformed saved data fail without disturbing the editor',()=>{
 const allowed=new Set(['pump'])
 for(const text of ['null','{}','{', ' '.repeat(17000)]){
  expect(readCatalogFavorites(allowed,{getItem:()=>text,setItem:()=>{}}).size).toBe(0)
 }
 const blocked={getItem:()=>{throw Error('blocked')},setItem:()=>{throw Error('blocked')}}
 expect(readCatalogFavorites(allowed,blocked).size).toBe(0)
 expect(()=>saveCatalogFavorites(allowed,blocked)).not.toThrow()
})
