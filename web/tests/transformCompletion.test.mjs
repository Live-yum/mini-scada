import {it,expect} from 'vitest'
import {CompletionContext} from '@codemirror/autocomplete'
import {EditorState} from '@codemirror/state'
import {javascript} from '@codemirror/lang-javascript'
import {completeTransform} from '../src/features/screens/editor/bindings/transformCompletion'

function complete(doc,explicit=false){
 const state=EditorState.create({doc,extensions:[javascript()]})
 return completeTransform(new CompletionContext(state,doc.length,explicit))
}
const labels=result=>result?.options.map(option=>option.label)??[]

it('offers interpreter variables, namespace fields and functions, not JavaScript globals',()=>{
 const values=complete('return val')
 expect(values.from).toBe(7)
 expect(labels(values)).toContain('value')
 expect(labels(values)).not.toContain('window')
 expect(labels(complete('return Math.'))).toEqual(expect.arrayContaining(['round','sqrt']))
 expect(labels(complete('return data.'))).toEqual(expect.arrayContaining(['timestamp','pointId']))
 expect(labels(complete('return data.'))).not.toContain('constructor')
 expect(labels(complete('return value.toF'))).toEqual(['toFixed'])
 expect(labels(complete('',true))).toContain('return')
})
it('tracks prior in-scope variables and does not complete inside comments or strings',()=>{
 expect(labels(complete('let reading = 2;\nreturn rea'))).toContain('reading')
 expect(labels(complete('if (value) { const inside = 2; return ins'))).toContain('inside')
 expect(labels(complete('if (value) { const inside = 2; }\nreturn ins'))).not.toContain('inside')
 expect(complete('// val')).toBeNull()
 expect(complete('return "val')).toBeNull()
})
