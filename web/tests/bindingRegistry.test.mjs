import assert from 'node:assert/strict'
import { test } from 'vitest'
import { numericBindingRegistry, isNumericAnimationProperty } from '../src/shared/scene/model/bindingRegistry'
import { validateManualBinding } from '../src/features/screens/editor/bindings/manualBindingValidation'
import { compileScene, evaluateLevel, evaluateOpacity, evaluateRotation } from '../src/shared/scene/model/compileScene'
import { runtimeLevelOverride, runtimeOpacityOverride, runtimeRotationOverride } from '../src/shared/scene/model/runtimeBindings'

const pointId = 'a'.repeat(32)
const specs = [
  ['rotation', 'degrees', 'defaultDegrees', 'unknownDegrees', [90, 0, 45], evaluateRotation, runtimeRotationOverride],
  ['opacity', 'opacity', 'defaultOpacity', 'unknownOpacity', [1, 0.6, 0.3], evaluateOpacity, runtimeOpacityOverride],
  ['level', 'level', 'defaultLevel', 'unknownLevel', [0.5, 0, 0.2], evaluateLevel, runtimeLevelOverride],
]
const bindingFor = (property, field, fallback, unknown, [mapped, def, fault]) => ({
  property, op: 'mapRange', pointIds: [pointId],
  params: {ranges:[{min:0,max:100,[field]:mapped},{min:20,max:120,[field]:def}], [fallback]:def, [unknown]:fault},
})
const rect = bindings => ({id:'rect',type:'rect',layerId:'layer',transform:[1,0,0,1,0,0],geometry:{width:10,height:10},style:{},bindings,actions:[]})
const scene = bindings => ({canvas:{width:12,height:12},objects:[rect(bindings)],layers:[{id:'layer'}]})
const asSelected = plan => [{count:1,plan}]

test('registry agrees with the retained oracle and actual compiler for Good, bad, stale and missing samples', () => {
  for (const [property, field, fallback, unknown, values, evaluate, oracle] of specs) {
    const binding = bindingFor(property,field,fallback,unknown,values)
    const compiled = compileScene(scene([binding]))
    const entry = compiled.includedEntries[0]
    assert.equal(entry.dynamic[property][0].plan.kind,'eval')
    assert.equal(numericBindingRegistry[property].compile(binding).id,pointId)
    for (const sample of [undefined,{quality:'good',value:0},{quality:'good',value:42},{quality:'good',value:100},{quality:'good',value:120},
      {quality:'good',value:'42'},{quality:'good',value:NaN},{quality:'bad',value:0},{quality:'stale',value:0}]) {
      const samples = sample ? {[pointId]:sample} : {}
      assert.deepEqual(evaluate(entry.dynamic[property],samples),oracle([{bindings:[binding]}],samples),`${property} ${JSON.stringify(sample)}`)
    }
    assert.equal(evaluate(entry.dynamic[property],{[pointId]:{quality:'good',value:42}}).override,values[0])
    assert.deepEqual(evaluate(asSelected({kind:'invalid'}),{}),oracle([{bindings:[{...binding,op:'bogus'}]}],{}))
    assert.deepEqual(evaluate([{count:2,plan:null}],{}),oracle([{bindings:[binding,binding]}],{}))
    const inherited = {...binding,pointIds:['b'.repeat(32)]}
    const chain = [{bindings:[binding]},{bindings:[inherited]}]
    assert.deepEqual(evaluate([...asSelected(numericBindingRegistry[property].compile(binding)), ...asSelected(numericBindingRegistry[property].compile(inherited))],
      {[pointId]:{quality:'good', value:42}}),oracle(chain,{[pointId]:{quality:'good',value:42}}))
    binding.params.ranges[0][field] = 999
    assert.equal(evaluate(entry.dynamic[property],{[pointId]:{quality:'good',value:42}}).override,values[0], 'compiled ranges own their numbers')
  }
})

test('authoring shares bounded schemas without exposing unregistered rules or widening point types', () => {
  assert.equal(isNumericAnimationProperty('__proto__'),false)
  assert.equal(isNumericAnimationProperty('constructor'),false)
  assert.ok(Object.isFrozen(numericBindingRegistry))
  for (const [property, field, fallback, unknown, values] of specs) {
    const binding = bindingFor(property,field,fallback,unknown,values)
    const author = (params, overrides={}) => validateManualBinding({object:rect([]),point:{id:pointId,type:'float64'},property,op:'mapRange',paramsJSON:JSON.stringify(params),...overrides})
    assert.deepEqual(author(binding.params),{op:'mapRange',params:binding.params})
    assert.throws(()=>author(binding.params,{point:{id:pointId,type:'int64'}}),/数值测点/)
    for (const invalid of [
      {...binding.params,expression:'1+2'}, {...binding.params,[fallback]:null}, {...binding.params,[unknown]:values[1]},
      {...binding.params,ranges:[{min:3,max:0,[field]:values[0]}]}, {...binding.params,ranges:Array(65).fill(binding.params.ranges[0])},
    ]) {
      assert.equal(numericBindingRegistry[property].compile({...binding,params:invalid}),null)
      assert.throws(()=>author(invalid),/区间或回退/)
    }
    assert.equal(numericBindingRegistry[property].compile({...binding,property:'other'}),null)
    assert.equal(numericBindingRegistry[property].compile({...binding,badPolicy:'zero'}),null)
    assert.equal(numericBindingRegistry[property].compile({...binding,pointIds:[]}),null)
  }
})
