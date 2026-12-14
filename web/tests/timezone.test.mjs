import {vueModuleURL} from './helpers/vueModuleURL.mjs'
import { test } from 'vitest'
import assert from 'node:assert/strict'
import {execFileSync} from 'node:child_process'
import {build} from 'esbuild'
import {dirname, resolve} from 'node:path'
import {fileURLToPath} from 'node:url'
import {
  DEFAULT_TIMEZONE, isValidTimeZone, normalizeTimeZone, zonedParts, zoneOffsetMs,
  resolveLocalInput, parseLocalInputToUTC, formatInZone, formatDateInZone, formatTimeInZone,
  formatAxisInZone, formatInputInZone, zoneLabel, convertZoneInput, toTimeMs,
} from '../src/shared/time/time'
import {historyQuery, historyQueryPayload, sameHistoryQuery, normalizeHistoryResponse} from '../src/features/history/historyQuery'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')

// D11: bundle the real timeZone state module (GET /settings only for admins).
// The read-only view flow applies the zone from the exchange response or the
// authorized runtime response header instead.
const tzBundle = await build({
  entryPoints: [resolve(root, 'src/shared/time/timeZone.ts')],
  bundle: true, write: false, format: 'esm', platform: 'node', external: ['vue'], logLevel: 'silent',
  plugins: [{
    name: 'timezone-state-stub',
    setup (b) {
      b.onResolve({filter: /^\.\.\/api\/client$/}, () => ({path: 'api', namespace: 'tz-stub'}))
      b.onLoad({filter: /.*/, namespace: 'tz-stub'}, () => ({contents: 'export function request(...args){return globalThis.__tzRequest(...args)}', loader: 'js'}))
    },
  }],
})
const tzCode = tzBundle.outputFiles[0].text.replaceAll('from "vue"', `from ${JSON.stringify(vueModuleURL())}`)
const timeZoneState = await import(`data:text/javascript;base64,${Buffer.from(tzCode).toString('base64')}`)
// historyQuery 已迁移为 TS：独立 node 进程无法直接 import .ts，先用 esbuild 打包成
// data URL 再交给子进程，保证仍然在真实独立进程、不同 TZ 下执行同一段查询逻辑。
const queryBundle = await build({
  entryPoints: [resolve(root, 'src/features/history/historyQuery.ts')],
  bundle: true, write: false, format: 'esm', platform: 'node', logLevel: 'silent',
})
const historyQueryURL = `data:text/javascript;base64,${Buffer.from(queryBundle.outputFiles[0].text).toString('base64')}`
// time.ts 同样已迁移为 TS：用 esbuild 打包成 data URL 后再注入子进程脚本，
// 保持“真实独立进程 + 不同 TZ 执行同一段时区逻辑”的测试意图，同时不依赖 .ts 加载器。
const timeBundle = await build({
  entryPoints: [resolve(root, 'src/shared/time/time.ts')],
  bundle: true, write: false, format: 'esm', platform: 'node', logLevel: 'silent',
})
const timeModuleURL = `data:text/javascript;base64,${Buffer.from(timeBundle.outputFiles[0].text).toString('base64')}`
const iso = ms => new Date(ms).toISOString()
const baseForm = {pointIds: ['p'], mode: 'raw', aggregation: 'avg', bucketMs: 60000}

// 统一时区模块必须与服务端默认值一致：internal/transport/settings.go defaultSystemSettings
// 使用 UTC；界面不得再固定 Asia/Shanghai 或依赖浏览器本地时区。
test('默认时区与服务端一致，非法时区配置回退 UTC', () => {
  assert.equal(DEFAULT_TIMEZONE, 'UTC')
  assert.equal(normalizeTimeZone('Asia/Shanghai'), 'Asia/Shanghai')
  assert.equal(normalizeTimeZone('America/New_York'), 'America/New_York')
  assert.equal(isValidTimeZone('America/Argentina/Buenos_Aires'), true)
  for (const invalid of ['', 'Mars/Olympus', ' Asia/Shanghai', 'Asia/Shanghai\n', 'x'.repeat(65), 42, null, undefined]) {
    assert.equal(isValidTimeZone(invalid), false)
    assert.equal(normalizeTimeZone(invalid), 'UTC')
  }
})

// 浏览器所在时区不得影响结果：同一模块在进程 TZ 变化时输出必须一致。
test('解析与格式化不依赖浏览器/进程本地时区', () => {
  const saved = process.env.TZ
  try {
    const runs = []
    for (const zone of ['UTC', 'Asia/Shanghai', 'America/Los_Angeles', 'Pacific/Kiritimati']) {
      process.env.TZ = zone
      runs.push(JSON.stringify({
        parsed: parseLocalInputToUTC('2026-12-10T08:00', 'Asia/Shanghai'),
        formatted: formatInZone(Date.UTC(2026, 11, 31, 15, 59), 'Asia/Shanghai'),
        input: formatInputInZone(Date.UTC(2026, 11, 10, 0, 30), 'Asia/Shanghai'),
      }))
    }
    assert.equal(new Set(runs).size, 1)
  } finally {
    if (saved === undefined) delete process.env.TZ
    else process.env.TZ = saved
  }
})

// 真正在多个独立的浏览器（进程）时区下执行同一段逻辑，证明结果只由配置时区决定。
test('独立进程在不同 TZ 下得到一致的配置时区结果', () => {
  const moduleUrl = timeModuleURL
  const queryUrl = historyQueryURL
  const script = 'import {parseLocalInputToUTC, formatInZone, formatInputInZone, zoneLabel} from ' + JSON.stringify(moduleUrl) + ';'
    + 'import {historyQuery} from ' + JSON.stringify(queryUrl) + ';'
    + 'const q=historyQuery({pointIds:["p"],start:"2026-12-10T08:00",end:"2026-12-10T09:00",mode:"raw",aggregation:"avg",bucketMs:60000,timeZone:"Asia/Shanghai"});'
    + 'console.log(JSON.stringify({local:Intl.DateTimeFormat().resolvedOptions().timeZone,parsed:parseLocalInputToUTC("2026-12-10T08:00","Asia/Shanghai"),formatted:formatInZone(1796860800000,"America/New_York"),input:formatInputInZone(1796860800000,"Asia/Shanghai"),label:zoneLabel("Asia/Shanghai",1796860800000),start:q.start,end:q.end}))'
  const run = zone => JSON.parse(execFileSync(process.execPath, ['--input-type=module', '-e', script], {
    env: {...process.env, TZ: zone}, encoding: 'utf8',
  }).trim())
  const asUTC = run('UTC')
  const asShanghai = run('Asia/Shanghai')
  const asLosAngeles = run('America/Los_Angeles')
  const {local: _u, ...utcResult} = asUTC
  const {local: _s, ...shanghaiResult} = asShanghai
  const {local: _l, ...losAngelesResult} = asLosAngeles
  assert.deepEqual(shanghaiResult, utcResult)
  assert.deepEqual(losAngelesResult, utcResult)
  assert.deepEqual(utcResult, {
    parsed: Date.UTC(2026, 11, 10, 0, 0),
    formatted: '2026年12月9日 19:00:00',
    input: '2026-12-10T08:00',
    label: 'Asia/Shanghai（UTC+08:00）',
    start: '2026-12-10T00:00:00.000Z',
    end: '2026-12-10T01:00:00.000Z',
  })
  assert.deepEqual([asUTC.local, asShanghai.local], ['UTC', 'Asia/Shanghai'])
})

test('解析墙上时间与绝对时间，拒绝非法输入', () => {
  assert.equal(iso(parseLocalInputToUTC('2026-12-10T08:00', 'Asia/Shanghai')), '2026-12-10T00:00:00.000Z')
  assert.equal(iso(parseLocalInputToUTC('2026-12-10T00:00', 'UTC')), '2026-12-10T00:00:00.000Z')
  // 显式偏移/Z 的输入按其绝对瞬间处理，不受配置时区影响
  assert.equal(iso(parseLocalInputToUTC('2026-12-10T08:00:00+08:00', 'UTC')), '2026-12-10T00:00:00.000Z')
  assert.equal(iso(parseLocalInputToUTC('2026-12-10T00:00:00Z', 'Asia/Shanghai')), '2026-12-10T00:00:00.000Z')
  assert.equal(parseLocalInputToUTC(new Date('2026-12-10T00:00:00Z'), 'Asia/Shanghai'), Date.UTC(2026, 11, 10))
  assert.equal(parseLocalInputToUTC(Date.UTC(2026, 11, 10), 'Asia/Shanghai'), Date.UTC(2026, 11, 10))
  assert.deepEqual(resolveLocalInput('2026-12-10T08:00', 'Asia/Shanghai'), {ms: Date.UTC(2026, 11, 10), adjusted: 'exact'})
  assert.equal(resolveLocalInput('2026-12-10T08:00:00Z', 'Asia/Shanghai').adjusted, 'absolute')
  for (const bad of ['', 'bad', '2026-02-30T00:00', '2026-13-01T00:00', '2026-12-10T24:00', '2026-12-10']) {
    assert.throws(() => parseLocalInputToUTC(bad, 'UTC'))
  }
  assert.equal(toTimeMs('bad'), null)
  assert.equal(toTimeMs(Number.NaN), null)
  assert.equal(formatInZone(Number.NaN), '—')
})

test('跨日/跨年按配置时区换算，存储仍是 UTC', () => {
  const instant = Date.UTC(2026, 11, 31, 15, 59) // 2026-12-31T15:59Z
  assert.equal(iso(instant), '2026-12-31T15:59:00.000Z')
  assert.equal(formatInputInZone(instant, 'Asia/Shanghai'), '2026-12-31T23:59')
  assert.equal(formatInputInZone(instant, 'UTC'), '2026-12-31T15:59')
  assert.equal(formatInputInZone(instant, 'Pacific/Kiritimati'), '2027-01-01T05:59')
  assert.equal(formatInputInZone(instant, 'America/Los_Angeles'), '2026-12-31T07:59')
  assert.deepEqual(zonedParts(instant, 'Pacific/Kiritimati'), {year: 2027, month: 1, day: 1, hour: 5, minute: 59, second: 0})
  assert.equal(formatInputInZone(Date.UTC(2026, 11, 9, 17, 30), 'Asia/Shanghai'), '2026-12-10T01:30')
  assert.match(formatInZone(instant, 'Asia/Shanghai'), /23:59:00/)
  assert.match(formatInZone(instant, 'Pacific/Kiritimati'), /2027/)
  // 历史范围跨日时边界仍以 UTC 瞬间表达
  const query = historyQuery({...baseForm, start: '2026-12-31T23:30', end: '2027-01-01T00:30', timeZone: 'Asia/Shanghai'})
  assert.equal(query.start, '2026-12-31T15:30:00.000Z')
  assert.equal(query.end, '2026-12-31T16:30:00.000Z')
})

test('DST 不存在时间顺延，重复时间取较早一次', () => {
  const spring = resolveLocalInput('2026-03-08T02:30', 'America/New_York')
  assert.equal(spring.adjusted, 'nonexistent')
  assert.equal(iso(spring.ms), '2026-03-08T07:30:00.000Z')
  assert.equal(formatInputInZone(spring.ms, 'America/New_York'), '2026-03-08T03:30')
  const fall = resolveLocalInput('2026-11-01T01:30', 'America/New_York')
  assert.equal(fall.adjusted, 'ambiguous')
  assert.equal(iso(fall.ms), '2026-11-01T05:30:00.000Z')
  assert.equal(formatInputInZone(fall.ms, 'America/New_York'), '2026-11-01T01:30')
  assert.equal(parseLocalInputToUTC('2026-11-01T01:00', 'America/New_York'), Date.UTC(2026, 10, 1, 5, 0))
  assert.equal(parseLocalInputToUTC('2026-11-01T01:59', 'America/New_York'), Date.UTC(2026, 10, 1, 5, 59))
  const berlinSpring = resolveLocalInput('2026-03-29T02:30', 'Europe/Berlin')
  assert.deepEqual([berlinSpring.adjusted, iso(berlinSpring.ms)], ['nonexistent', '2026-03-29T01:30:00.000Z'])
  const berlinFall = resolveLocalInput('2026-10-25T02:30', 'Europe/Berlin')
  assert.deepEqual([berlinFall.adjusted, iso(berlinFall.ms)], ['ambiguous', '2026-10-25T00:30:00.000Z'])
})

test('格式化与时区标签使用 IANA 名称和该瞬间的 UTC 偏移', () => {
  assert.equal(zoneLabel('Asia/Shanghai', Date.UTC(2026, 0, 1)), 'Asia/Shanghai（UTC+08:00）')
  assert.equal(zoneLabel('UTC', Date.UTC(2026, 0, 1)), 'UTC（UTC+00:00）')
  assert.equal(zoneLabel('Asia/Kolkata', Date.UTC(2026, 0, 1)), 'Asia/Kolkata（UTC+05:30）')
  assert.equal(zoneLabel('America/New_York', Date.UTC(2026, 0, 1)), 'America/New_York（UTC-05:00）')
  assert.equal(zoneLabel('America/New_York', Date.UTC(2026, 6, 1)), 'America/New_York（UTC-04:00）')
  assert.equal(zoneLabel('Mars/Olympus', Date.UTC(2026, 0, 1)), 'UTC（UTC+00:00）')
  assert.equal(zoneOffsetMs(Date.UTC(2026, 0, 1), 'Asia/Shanghai'), 8 * 3600000)
  assert.equal(zoneOffsetMs(Date.UTC(2026, 0, 1), 'America/New_York'), -5 * 3600000)
  assert.equal(formatTimeInZone(Date.UTC(2026, 0, 1, 0, 30), 'Asia/Shanghai'), '08:30:00')
  assert.equal(formatDateInZone(Date.UTC(2026, 0, 1, 0, 30), 'Asia/Shanghai'), '2026年1月1日')
  assert.match(formatInZone(Date.UTC(2026, 0, 1, 0, 30), 'Asia/Shanghai'), /^2026年1月1日 08:30:00$/)
  assert.equal(formatAxisInZone(Date.UTC(2026, 11, 10, 0, 30), 'Asia/Shanghai'), '12/10 08:30')
})

test('墙上时间往返稳定（含半小时偏移与 DST 两侧）', () => {
  const cases = [
    ['2026-12-10T00:00', 'UTC'],
    ['2026-12-10T08:00', 'Asia/Shanghai'],
    ['2026-12-10T12:34', 'Asia/Kolkata'],
    ['2026-12-10T19:00', 'America/New_York'],
    ['2026-07-01T19:00', 'America/New_York'],
    ['2026-12-10T23:59', 'Pacific/Kiritimati'],
  ]
  for (const [wall, zone] of cases) assert.equal(formatInputInZone(parseLocalInputToUTC(wall, zone), zone), wall)
})

test('切换时区保持绝对瞬间，并回填新时区的墙上时间', () => {
  assert.equal(convertZoneInput('2026-12-10T08:00', 'Asia/Shanghai', 'UTC'), '2026-12-10T00:00')
  assert.equal(convertZoneInput('2026-12-10T00:00', 'UTC', 'Asia/Shanghai'), '2026-12-10T08:00')
  assert.equal(convertZoneInput('2026-12-10T08:00', 'Asia/Shanghai', 'Asia/Shanghai'), '2026-12-10T08:00')
  // 同一墙上时间在不同配置时区代表不同绝对瞬间；切换后查询范围不变
  const shanghai = historyQuery({...baseForm, start: '2026-12-10T08:00', end: '2026-12-10T09:00', timeZone: 'Asia/Shanghai'})
  const utc = historyQuery({...baseForm, start: '2026-12-10T08:00', end: '2026-12-10T09:00', timeZone: 'UTC'})
  assert.deepEqual([shanghai.start, shanghai.end, shanghai.timeZone], ['2026-12-10T00:00:00.000Z', '2026-12-10T01:00:00.000Z', 'Asia/Shanghai'])
  assert.equal(utc.start, '2026-12-10T08:00:00.000Z')
  // 展示时区不是 API 条件：请求载荷不含 timeZone，切换时区不应把已成功查询标记为条件改变
  assert.equal('timeZone' in historyQueryPayload(shanghai), false)
  assert.deepEqual(Object.keys(historyQueryPayload(shanghai)).sort(), ['aggregation', 'bucketMs', 'end', 'limit', 'mode', 'pointIds', 'start'])
  assert.equal(sameHistoryQuery(shanghai, {...shanghai, timeZone: 'UTC'}), true)
  assert.equal(sameHistoryQuery(shanghai, utc), false)
})

test('历史查询默认 UTC，并保持开始包含/结束排除与 DST 范围语义', () => {
  const fallback = historyQuery({...baseForm, start: '2026-12-10T08:00', end: '2026-12-10T09:00'})
  assert.deepEqual([fallback.start, fallback.timeZone], ['2026-12-10T08:00:00.000Z', 'UTC'])
  assert.equal(historyQuery({...baseForm, start: '2026-12-10T08:00', end: '2026-12-10T09:00', timeZone: 'Mars/Olympus'}).timeZone, 'UTC')
  assert.equal(historyQuery({...baseForm, start: '2026-12-10T08:00', end: '2026-12-10T09:00'}, {timeZone: 'Asia/Shanghai'}).timeZone, 'Asia/Shanghai')
  // 回拨日：墙上 00:30 -> 02:30 跨过重复的一小时，真实跨度 3 小时
  const fall = historyQuery({...baseForm, start: '2026-11-01T00:30', end: '2026-11-01T02:30', timeZone: 'America/New_York'})
  assert.deepEqual([fall.start, fall.end], ['2026-11-01T04:30:00.000Z', '2026-11-01T07:30:00.000Z'])
  // 前拨日：墙上 01:30 -> 03:30 只跨 1 小时真实时间
  const spring = historyQuery({...baseForm, start: '2026-03-08T01:30', end: '2026-03-08T03:30', timeZone: 'America/New_York'})
  assert.deepEqual([spring.start, spring.end], ['2026-03-08T06:30:00.000Z', '2026-03-08T07:30:00.000Z'])
  // 结束时间必须严格晚于开始时间（同一墙上时间也不行）
  assert.throws(() => historyQuery({...baseForm, start: '2026-12-10T08:00', end: '2026-12-10T08:00', timeZone: 'Asia/Shanghai'}))
  assert.throws(() => historyQuery({...baseForm, start: '2026-12-10T09:00', end: '2026-12-10T08:00'}))
  // 样本边界：按 UTC 比较，开始包含、结束排除；查询本身按配置时区解释输入
  const query = historyQuery({...baseForm, start: '2026-12-10T00:00', end: '2026-12-10T01:00', timeZone: 'Asia/Shanghai'})
  const startInclusive = {items: [{pointId: 'p', samples: [{time: query.start, value: 1, quality: 'good'}]}], nextCursor: ''}
  assert.equal(normalizeHistoryResponse(startInclusive, query, {p: 'int32'}).items[0].samples.length, 1)
  const endExclusive = {items: [{pointId: 'p', samples: [{time: query.end, value: 1, quality: 'good'}]}], nextCursor: ''}
  assert.throws(() => normalizeHistoryResponse(endExclusive, query, {p: 'int32'}))
  // 上海墙上的 00:00-01:00 对应 UTC 前一天 16:00-17:00，样本边界按 UTC 判断
  const shanghaiSample = {items: [{pointId: 'p', samples: [{time: '2026-12-09T16:10:00Z', value: 1, quality: 'good'}]}], nextCursor: ''}
  assert.equal(normalizeHistoryResponse(shanghaiSample, query, {p: 'int32'}).items[0].samples.length, 1)
  const utcQuery = historyQuery({...baseForm, start: '2026-12-10T00:00', end: '2026-12-10T01:00', timeZone: 'UTC'})
  const utcSample = {items: [{pointId: 'p', samples: [{time: '2026-12-10T00:10:00Z', value: 1, quality: 'good'}]}], nextCursor: ''}
  assert.equal(normalizeHistoryResponse(utcSample, utcQuery, {p: 'int32'}).items[0].samples.length, 1)
  // 上海查询范围不包含 UTC 00:10（即上海 08:10）的样本
  assert.throws(() => normalizeHistoryResponse(utcSample, query, {p: 'int32'}))
})

// D11: the configured zone is applied from an authorized server response and a
// failed load is explicit, never a silent "success" with UTC pretending to be
// the configured value.
test('受限会话从响应应用 IANA 时区，非法值与失败回退北京时间 且明确标记', () => {
  const {applyServerTimeZone, reportTimeZoneUnavailable, configuredTimeZone, timeZoneLoaded, timeZoneError, timeZoneLabel} = timeZoneState
  assert.equal(applyServerTimeZone('Asia/Shanghai'), true)
  assert.equal(configuredTimeZone.value, 'Asia/Shanghai')
  assert.equal(timeZoneLoaded.value, true)
  assert.equal(timeZoneError.value, '')
  assert.equal(timeZoneLabel.value, 'Asia/Shanghai（UTC+08:00）')
  // DST zones remain the IANA name; formatting uses each instant's offset.
  assert.equal(applyServerTimeZone('America/New_York'), true)
  assert.equal(configuredTimeZone.value, 'America/New_York')
  assert.equal(formatInputInZone(Date.UTC(2026, 0, 15, 12, 0), configuredTimeZone.value), '2026-01-15T07:00')
  assert.equal(formatInputInZone(Date.UTC(2026, 6, 15, 12, 0), configuredTimeZone.value), '2026-07-15T08:00')
  // Absent/invalid values never overwrite a valid configured zone and never
  // claim the configuration was loaded.
  for (const bad of [undefined, null, '', 'Mars/Olympus', ' Asia/Shanghai', 'x'.repeat(65)]) {
    assert.equal(applyServerTimeZone(bad), false)
  }
  assert.equal(configuredTimeZone.value, 'America/New_York')
  // An explicit failure marker resets to the Beijing fallback but stays
  // visible to the page (unsatisfied load, not a fake success).
  reportTimeZoneUnavailable('画面令牌会话未提供有效的服务端时区配置')
  assert.equal(configuredTimeZone.value, 'Asia/Shanghai')
  assert.equal(timeZoneLoaded.value, false)
  assert.match(timeZoneError.value, /时区配置/)
})

test('管理员设置读取成功应用时区，失败保留明确错误', async () => {
  const {loadConfiguredTimeZone, reportTimeZoneUnavailable, configuredTimeZone, timeZoneLoaded, timeZoneError, setConfiguredTimeZone} = timeZoneState
  setConfiguredTimeZone('UTC')
  assert.equal(await loadConfiguredTimeZone(true), 'UTC')
  globalThis.__tzRequest = async () => ({system: {settings: {timezone: 'Asia/Shanghai'}}})
  assert.equal(await loadConfiguredTimeZone(true), 'Asia/Shanghai')
  assert.equal(configuredTimeZone.value, 'Asia/Shanghai')
  assert.equal(timeZoneLoaded.value, true)
  assert.equal(timeZoneError.value, '')
  // A failed admin read must not silently present UTC as loaded configuration.
  globalThis.__tzRequest = async () => { throw Error('权限不足') }
  assert.equal(await loadConfiguredTimeZone(true), 'Asia/Shanghai')
  assert.match(timeZoneError.value, /权限不足/)
  delete globalThis.__tzRequest
  // A 401 from the admin API never produces a "loaded" marker for a view page.
  globalThis.__tzRequest = async () => { throw Error('请先登录或使用有效的画面令牌') }
  reportTimeZoneUnavailable('画面令牌会话未提供有效的服务端时区配置')
  assert.equal(configuredTimeZone.value, 'Asia/Shanghai')
  assert.equal(timeZoneLoaded.value, false)
  delete globalThis.__tzRequest
})
