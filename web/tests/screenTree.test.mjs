import { test } from 'vitest'
import assert from 'node:assert/strict'
import {buildFolderTree, filterFolderTree, visibleFolderTree, canDropFolder, folderDescendants, folderFilterIds, folderPath} from '../src/features/screens/screenTree'

const folders = [
  {id: 'b', name: 'B', parentId: 'a'},
  {id: 'a', name: 'A'},
  {id: 'c', name: 'C', parentId: 'b'},
  {id: 'orphan', name: 'O', parentId: 'missing'},
  {id: 'root2', name: 'Z'},
]

test('folder tree is ordered, indented and survives cycles', () => {
  const rows = buildFolderTree(folders)
  assert.deepEqual(rows.map(row => [row.id, row.depth]), [['a', 0], ['b', 1], ['c', 2], ['orphan', 0], ['root2', 0]])
  const cyclic = buildFolderTree([{id: 'x', parentId: 'y', name: 'X'}, {id: 'y', parentId: 'x', name: 'Y'}])
  assert.equal(cyclic.length, 2)
})

test('folder search keeps the ancestor path and is safe for cyclic data', () => {
  assert.deepEqual(filterFolderTree(folders, ' c ').map(row => row.id), ['a', 'b', 'c'])
  assert.deepEqual(filterFolderTree(folders, 'B').map(row => row.id), ['a', 'b'])
  assert.deepEqual(filterFolderTree(folders, 'no match'), [])
  assert.deepEqual(filterFolderTree(folders, '').map(row => row.id), buildFolderTree(folders).map(row => row.id))
  const cyclic = [{id:'x', parentId:'y', name:'Pump'}, {id:'y', parentId:'x', name:'Other'}]
  assert.deepEqual(new Set(filterFolderTree(cyclic, 'pump').map(row => row.id)), new Set(['x', 'y']))
})

test('folder expansion hides descendants and search reveals the matching path', () => {
  assert.deepEqual(visibleFolderTree(folders, '', new Set()).map(row => row.id), ['a','orphan','root2'])
  assert.deepEqual(visibleFolderTree(folders, '', new Set(['a'])).map(row => row.id), ['a','b','orphan','root2'])
  assert.deepEqual(visibleFolderTree(folders, '', new Set(['a','b'])).map(row => row.id), ['a','b','c','orphan','root2'])
  assert.deepEqual(visibleFolderTree(folders, 'C', new Set()).map(row => [row.id,row.expanded]), [['a',true],['b',true],['c',false]])
  assert.equal(visibleFolderTree([{id:'x',parentId:'y'}, {id:'y',parentId:'x'}], '', new Set()).length, 1)
})

test('descendants and drop rules prevent folder cycles', () => {
  assert.deepEqual([...folderDescendants(folders, 'a')].sort(), ['b', 'c'])
  assert.equal(canDropFolder(folders, 'a', ''), true)
  assert.equal(canDropFolder(folders, 'a', 'c'), false)
  assert.equal(canDropFolder(folders, 'c', 'a'), true)
  assert.equal(canDropFolder(folders, 'a', 'a'), false)
  assert.equal(canDropFolder(folders, 'a', 'missing'), false)
})

test('folder path and filter include descendants', () => {
  assert.equal(folderPath(folders, 'c'), 'A / B / C')
  assert.equal(folderPath(folders, 'irrelevant'), '')
  assert.equal(folderFilterIds(folders, ''), null)
  assert.deepEqual([...folderFilterIds(folders, 'a')].sort(), ['a', 'b', 'c'])
})
