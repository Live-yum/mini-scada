import {test,expect} from 'vitest'
import {polygonFill, importedTextOffset, fitTagScale} from '../src/shared/scene/model/importedPaint'

test('HT gradients use relative axes and strictly hexadecimal colour stops',()=>{
 const style={gradientColor:'#fff',gradientDirection:'linear.east'}
 expect(polygonFill('#888',style)).toEqual({type:'linear',from:'left',to:'right',stops:['#888','#fff']})
 expect(polygonFill('#888',{...style,gradientDirection:'linear.south'})).toMatchObject({from:'top',to:'bottom'})
 expect(polygonFill('#888',{...style,gradientColor:'url(untrusted)'})).toBe('#888')
 expect(polygonFill('#888',{...style,gradientDirection:'radial'})).toBe('#888')
 expect(polygonFill(undefined,style)).toBeUndefined()
})

test('native text gets no import-specific adjustment',()=>{
 expect(importedTextOffset({},16,'Arial',120,32,'center','middle')).toBeUndefined()
})

test('centred imported tags keep natural width where possible and fit the source box otherwise',()=>{
 expect(fitTagScale(0.92,80,78)).toBe(1)
 expect(fitTagScale(1.03,90,100)).toBe(0.9)
 expect(fitTagScale(0.8,90,100)).toBe(0.8)
 expect(fitTagScale(0.8,90,NaN)).toBe(0.8)
})
