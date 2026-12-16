import { test } from 'vitest'
import assert from 'node:assert/strict'
import { crosshair, inspectionHTML, inspectionSeries } from '../src/features/history/historyInspection'

test('hover inspection shows each point time and actual quality independently, never interpolating gaps', () => {
  const source = new Map([
    ['a', inspectionSeries('A<&>', 'kPa', [{timeMs:1000,value:32,quality:'good'},{timeMs:2000,value:null,quality:'bad'}])],
    ['b', inspectionSeries('B', '', [{timeMs:1002,value:false,quality:'uncertain'}])],
  ])
  const format = (raw, sources = source) => inspectionHTML(raw,sources,x=>`TIME-${x}`,quality=>quality)
  const html = format([
    {seriesId:'a',marker:'<script>ignore</script>',axisValue:1500,value:[1000,32]},
    {seriesId:'b',axisValue:1500,value:[1002,0]},
    {seriesId:'a',value:[2000,null]},
    {seriesId:'b',value:[2200,null]},
    {seriesId:'not-in-query',value:[3000,123]},
  ])
  assert.match(html,/A&lt;&amp;&gt;<\/strong> · TIME-1000 · 32 kPa · good/)
  assert.match(html,/B<\/strong> · TIME-1002 · false · uncertain/)
  assert.match(html,/TIME-2000 · — · bad/)
  assert.match(html,/TIME-2200 · 无样本/)
  assert.doesNotMatch(html,/TIME-1500|TIME-3000|<script>/)
  assert.equal(format(null),'')
})
test('crosshair uses the supplied current theme colors without controlling chart data', () => {
  const option = crosshair('#222222','#dddddd','#111111')
  assert.equal(option.type,'cross')
  assert.equal(option.crossStyle.color,'#222222')
  assert.equal(option.label.backgroundColor,'#dddddd')
  assert.equal(option.label.color,'#111111')
})
