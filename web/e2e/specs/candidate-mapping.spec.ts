// 候选映射与绑定交互（断言迁移自 scripts/ui_r7_candidate_mapping.py 的映射链路）：
// 1) 无候选的 fixture 导入后候选面板显示空态（明确提示而非报错）；
// 2) 测点面板建议进入样式绑定：绑定后草稿可见、页面状态一致；
// 3) 真实语料（MGP_CORPUS_DIR 指向流程图目录）存在时，验证候选建议绑定正路径。
import { expect, test } from '@playwright/test'
import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { loadRuntime } from '../helpers/runtime'
import { objectSelectable } from '../../src/features/screens/editor/editorCapabilities'

const HERE = resolve(fileURLToPath(import.meta.url), '..', '..', '..')
const REPO = resolve(HERE, '..')
const FIXTURE = resolve(REPO, 'internal', 'mgp', 'testdata', 'fixtures', 'fixture_rect.mgp')
const CORPUS_DIR = process.env.MGP_CORPUS_DIR ?? ''

interface ApiResult { status: number; data: any }

async function api(base: string, cookie: string, csrf: string, path: string, body?: unknown, method?: string): Promise<ApiResult> {
  const response = await fetch(base + '/api/v1' + path, {
    method: method ?? (body === undefined ? 'GET' : 'POST'),
    headers: {
      'Origin': base,
      ...(body !== undefined && !(body instanceof FormData) ? { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf } : {}),
      ...(body instanceof FormData ? { 'X-CSRF-Token': csrf } : {}),
      ...(cookie ? { 'Cookie': cookie } : {}),
    },
    body: body === undefined ? undefined : body instanceof FormData ? body : JSON.stringify(body),
  })
  let payload: any = {}
  try { payload = await response.json() } catch { /* 空响应 */ }
  return { status: response.status, data: payload.data ?? payload }
}

// seedBindingScene 创建一个含文本图元的画面草稿并保存，返回画面信息。
async function seedScreen(base: string, cookie: string, csrf: string, slug: string, name: string): Promise<{ id: string; version: number }> {
  const created = await api(base, cookie, csrf, '/screens', { name, slug, mode: 'editable' })
  expect(created.status).toBeLessThan(400)
  const scene = {
    schemaVersion: 1,
    canvas: { width: 400, height: 300 },
    mode: 'editable',
    layers: [{ id: 'main' }],
    assets: [],
    objects: [
      { id: 'label', type: 'text', layerId: 'main', transform: [1, 0, 0, 1, 20, 20], geometry: { width: 200, height: 40, text: '绑定目标' }, style: { fill: '#102030', fontSize: 18 }, bindings: [], actions: [] },
      { id: 'lamp', type: 'rect', layerId: 'main', transform: [1, 0, 0, 1, 20, 100], geometry: { width: 60, height: 60 }, style: { fill: '#2f6fed' }, bindings: [], actions: [] },
    ],
  }
  const saved = await api(base, cookie, csrf, `/screens/${created.data.id}/draft`, { expectedVersion: created.data.version, scene }, 'PUT')
  expect(saved.status).toBe(200)
  return { id: created.data.id, version: created.data.version + 1 }
}

async function seedPoint(base: string, cookie: string, csrf: string, code: string, type: string): Promise<string> {
  const connections = await api(base, cookie, csrf, '/connections?pageSize=50')
  const existing = (connections.data.items ?? []).find((c: any) => c.name === 'mapping-sim')
  let connectionId = existing?.id as string | undefined
  if (!connectionId) {
    const created = await api(base, cookie, csrf, '/connections', { name: 'mapping-sim', protocol: 'simulator', description: '候选映射测试', options: {} })
    expect(created.status).toBeLessThan(400)
    connectionId = created.data.id
  }
  const created = await api(base, cookie, csrf, '/points', {
    connectionId, code, name: '映射-' + code, type, unit: type === 'float64' ? 'MPa' : '',
    value: type === 'bool' ? 1 : 1.28,
    source: { kind: 'constant', value: type === 'bool' ? true : 1.28 },
    scanMs: 1000,
    historyMode: 'off',
    historyMs: 1000,
  })
  expect(created.status, `创建测点 ${code}`).toBeLessThan(400)
  return created.data.id
}

test.describe('candidate mapping interaction', () => {
  test('无候选导入后候选面板显示空态', async ({ page }) => {
    const runtime = loadRuntime()
    // Import now creates an independent drawing. Setting an input without
    // confirming its review dialog leaves the original drawing selected.
    await page.context().addCookies([{ name: 'session', value: runtime.session, domain: '127.0.0.1', path: '/' }])
    await page.goto(runtime.baseURL + '/#/screens/' + runtime.screenId + '/edit')
    const [chooser] = await Promise.all([
      page.waitForEvent('filechooser'),
      page.getByRole('button', { name: '导入', exact: true }).click(),
    ])
    const filename = 'mapping-no-candidates.mgp'
    await chooser.setFiles({ name: filename, mimeType: 'application/octet-stream', buffer: readFileSync(FIXTURE) })
    const review = page.getByRole('dialog', { name: '导入图纸' })
    await expect(review.getByLabel('导入模式')).toHaveValue('editable')
    await review.getByRole('button', { name: '新建图纸', exact: true }).click()
    await expect(page.getByText('已导入「' + filename + '」', { exact: false })).toBeVisible({ timeout: 40_000 })
    const target = new URL(page.url()).hash.match(/^#\/screens\/([\da-f]{32})\/edit$/)?.[1]
    expect(target).toBeTruthy()
    expect(target).not.toBe(runtime.screenId)
    await page.getByRole('tab', { name: '列表', exact: true }).click()
    const row = page.locator('button.object-row').first()
    await row.click()
    await expect(row).toHaveAttribute('aria-pressed', 'true')
    await page.getByRole('tab', { name: '绑定概览', exact: true }).click()
    const panel = page.locator('.binding-candidates')
    await expect(panel).toBeVisible()
    await expect(panel).toContainText(/没有关联的候选测点|选择由导入生成的图元/)
    await expect(panel.locator('[role=alert], .candidate-row')).toHaveCount(0)
  })

  test('测点面板将建议带入样式，未经确认和保存不修改草稿', async ({ page }) => {
    const runtime = loadRuntime()
    const cookie = `session=${runtime.session}`
    const pointId = await seedPoint(runtime.baseURL, cookie, runtime.csrf, 'MAP-PT-01', 'float64')
    const screen = await seedScreen(runtime.baseURL, cookie, runtime.csrf, 'mapping-bind', '映射绑定画面')
    await page.context().addCookies([{ name: 'session', value: runtime.session, domain: '127.0.0.1', path: '/' }])
    await page.goto(`${runtime.baseURL}/#/screens/${screen.id}/edit`, { waitUntil: 'networkidle', timeout: 30_000 })
    // 画布选择文本图元（工具栏选择模式下点击图元）：直接用图层列表行更稳定。
    await page.getByRole('tab', { name: '列表' }).click()
    await page.locator('button.object-row[data-object-id="label"]').click()
    // 左栏测点页签搜索并绑定。
    await page.getByRole('tab', { name: '测点' }).click()
    const search = page.getByLabel('搜索测点')
    await search.fill('MAP-PT-01')
    await page.getByRole('button', { name: '搜索' }).click()
    const row = page.locator('.point-list li', { hasText: 'MAP-PT-01' })
    await expect(row).toBeVisible({ timeout: 15_000 })
    await page.getByRole('checkbox',{name:'自动保存草稿'}).uncheck()
    const screenPath='/screens/'+screen.id
    const before=await api(runtime.baseURL,cookie,runtime.csrf,screenPath)
    let oldBindingWrites=0
    page.on('request',req=>{
      if(new URL(req.url()).pathname==='/api/v1'+screenPath+'/bindings'&&req.method()==='POST')oldBindingWrites++
    })
    await row.getByRole('button', { name: '配置绑定', exact: true }).click()
    const editor=page.getByRole('dialog',{name:'数据绑定',exact:true})
    await expect(editor.getByRole('button',{name:'测点选择',exact:true})).toContainText('MAP-PT-01')
    const textRule=editor.getByRole('combobox').filter({has:page.getByRole('option',{name:'数值格式',exact:true})})
    await expect(textRule).toBeVisible()
    await expect(textRule).toHaveValue('formatNumber')
    await expect(editor.getByLabel('小数位数',{exact:true})).toHaveValue('2')
    await editor.getByRole('button',{name:'确定',exact:true}).click()
    await expect(editor).toHaveCount(0)
    const unsaved=await api(runtime.baseURL,cookie,runtime.csrf,screenPath+'/draft')
    expect(unsaved.data.screenVersion).toBe(screen.version)
    expect(unsaved.data.scene.objects.find((o:any)=>o.id==='label').bindings).toEqual([])
    const save=page.waitForResponse(res=>new URL(res.url()).pathname==='/api/v1'+screenPath+'/draft'&&res.request().method()==='PUT')
    await page.getByRole('button',{name:'保存草稿',exact:true}).click()
    expect((await save).status()).toBe(200)
    await expect(page.getByText('草稿已保存',{exact:true})).toBeVisible()
    expect(oldBindingWrites).toBe(0)
    expect((await api(runtime.baseURL,cookie,runtime.csrf,screenPath)).data.publishedVersionId).toBe(before.data.publishedVersionId)
    const draft = await api(runtime.baseURL, cookie, runtime.csrf, '/screens/' + screen.id + '/draft')
    expect(draft.status).toBe(200)
    expect(draft.data.screenVersion).toBe(screen.version + 1)
    const objects = draft.data.scene.objects
    const bindings = objects.find((o: any) => o.id === 'label').bindings
    expect(bindings).toHaveLength(1)
    expect(bindings[0]).toMatchObject({ property: 'text', op: 'formatNumber', pointIds: [pointId], params: {decimals:2,suffix:''} })
    expect(objects.find((o: any) => o.id === 'lamp').bindings).toEqual([])
  })

  test('真实语料候选建议绑定正路径（需 MGP_CORPUS_DIR）', async ({ page }) => {
    test.skip(!CORPUS_DIR || !existsSync(CORPUS_DIR), '未提供 MGP_CORPUS_DIR 真实语料目录，跳过候选正路径')
    const runtime = loadRuntime()
    const cookie = `session=${runtime.session}`
    // 选取语料中第一个 MGP。
    const { readdirSync } = await import('node:fs')
    const candidates = readdirSync(CORPUS_DIR).filter(n => n.toLowerCase().endsWith('.mgp')).sort()
    test.skip(candidates.length === 0, '语料目录无 MGP 文件')
    const corpusFile = resolve(CORPUS_DIR, candidates[0])
    const suffix = Date.now().toString(36)
    const created = await api(runtime.baseURL, cookie, runtime.csrf, '/screens', { name: '语料候选画面-' + suffix, slug: 'corpus-candidates-' + suffix, mode: 'editable' })
    expect(created.status, JSON.stringify(created.data)).toBeLessThan(400)
    const screenId: string = created.data.id
    const form = new FormData()
    form.append('file', new Blob([readFileSync(corpusFile)]), candidates[0])
    form.append('mode', 'editable')
    form.append('expectedVersion', String(created.data.version))
    form.append('replace', 'true')
    const task = await api(runtime.baseURL, cookie, runtime.csrf, `/screens/${screenId}/import`, form)
    expect(task.status).toBe(202)
    let status: any = {}
    for (let i = 0; i < 300; i++) {
      status = (await api(runtime.baseURL, cookie, runtime.csrf, `/import-tasks/${task.data.id}`)).data
      if (['completed', 'failed', 'cancelled'].includes(status.status)) break
      await new Promise(f => setTimeout(f, 100))
    }
    expect(status.status).toBe('completed')
    const cand = await api(runtime.baseURL, cookie, runtime.csrf, `/screens/${screenId}/binding-candidates`)
    expect(cand.status).toBe(200)
    const importedCandidates = cand.data.items as Array<{ id: string; name: string; sourceObjectId?: string | number | null; status: string }>
    expect(Array.isArray(importedCandidates), '候选端点必须返回 items 数组').toBe(true)
    expect(importedCandidates.length, '语料导入应产生候选测点').toBeGreaterThan(0)
    const draft = await api(runtime.baseURL, cookie, runtime.csrf, `/screens/${screenId}/draft`)
    expect(draft.status).toBe(200)
    const scene = draft.data.scene
    const objects = scene.objects as Array<Record<string, any>>
    const sourceIds = new Set(importedCandidates.map(candidate => String(candidate.sourceObjectId ?? '')).filter(Boolean))
    const parents = new Set(objects.map(object => object.parentId).filter(Boolean))
    // Match the candidate API's generated HT source IDs. Original MGP IDs in
    // compat.source are a different namespace and must not be guessed here.
    const selectable = objects.filter(object => object.sourceRef?.format === 'HT'
      && sourceIds.has(String(object.sourceRef.objectId ?? ''))
      && !parents.has(object.id) && objectSelectable(scene, object))
      .sort((a, b) => Number(a.type !== 'text') - Number(b.type !== 'text'))
    expect(selectable.length, '真实候选应能关联至少一个可选择的导入叶图元；无关联必须暴露为失败').toBeGreaterThan(0)
    const selected = selectable[0]
    const related = importedCandidates.filter(candidate => String(candidate.sourceObjectId ?? '') === String(selected.sourceRef.objectId))
    expect(related.length).toBeGreaterThan(0)
    // 浏览器侧：选中带来源的图元后候选面板给出建议或明确原因。
    await page.context().addCookies([{ name: 'session', value: runtime.session, domain: '127.0.0.1', path: '/' }])
    await page.goto(`${runtime.baseURL}/#/screens/${screenId}/edit`, { waitUntil: 'networkidle', timeout: 60_000 })
    await expect(page.locator('.scene-editor')).toBeVisible()
    await page.getByRole('tab', { name: '列表', exact: true }).click()
    const objectRow = page.locator('.object-row').and(page.locator('[data-object-id='+JSON.stringify(String(selected.id))+']'))
    await expect(objectRow).toHaveCount(1)
    await objectRow.click()
    await expect(objectRow).toHaveClass(/\bactive\b/)
    const response = page.waitForResponse(response => new URL(response.url()).pathname === `/api/v1/screens/${screenId}/binding-candidates` && response.request().method() === 'GET')
    await page.getByRole('tab', { name: '绑定概览', exact: true }).click()
    expect((await response).status()).toBe(200)
    const panel = page.locator('.binding-candidates')
    await expect(panel).toBeVisible({ timeout: 15_000 })
    const rows = panel.locator('.candidate-row')
    await expect(rows).toHaveCount(related.length, { timeout: 15_000 })
    expect((await rows.locator('strong').allTextContents()).sort()).toEqual(related.map(candidate => candidate.name).sort())
    await expect(panel.locator('[role=alert]')).toHaveCount(0)
    for (const row of await rows.all()) {
      const bind = row.getByRole('button', { name: '在样式中配置', exact: true })
      if (await bind.count()) {
        await expect(row.locator('.tag.ok')).toContainText('建议：')
        await expect(bind).toBeEnabled()
      } else {
        // A real unmatched/ambiguous/incompatible candidate must explain why.
        // Generic "无建议", query failures and an empty panel cannot pass.
        await expect(row.locator('.tag.warn')).toHaveText(/^(没有精确匹配的测点，请在样式绑定中选择|匹配到 \d+ 个测点，请人工选择|类型不兼容，请(?:手动|样式)绑定|int64 精度受限，请(?:手动|样式)绑定|可见性已有绑定|文本已有绑定|已确认绑定)$/)
      }
    }
  })
})
