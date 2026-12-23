import { expect, test } from '@playwright/test'
import { loadRuntime } from '../helpers/runtime'

test('十个并发草稿竞争同一图纸，发布及恢复保留获胜版本与共享图片', async () => {
  const { baseURL, session, csrf } = loadRuntime()
  const headers = { Cookie: 'session=' + session, Origin: baseURL, 'X-CSRF-Token': csrf }
  const root = baseURL + '/api/v1'
  const json = async (path: string, method = 'GET', body?: unknown) => {
    const res = await fetch(root + path, {
      method, headers: { ...headers, 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
    const payload = await res.json()
    expect(res.ok, method + ' ' + path + ' HTTP ' + res.status).toBe(true)
    return payload.data
  }
  const slug = 'draft-race-' + Date.now().toString(36)
  const screen = await json('/screens', 'POST', { name: '并发草稿验收', slug, mode: 'editable' })
  const path = '/screens/' + screen.id
  const png = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAAAQAAAAECAIAAAAmkwkpAAAAFElEQVR4nGPkORbIAANMDEgANwcAOZUBK/PZrRsAAAAASUVORK5CYII=', 'base64')
  const form = new FormData()
  form.set('file', new Blob([png], { type: 'image/png' }), 'shared.png')
  const upload = await fetch(root + path + '/assets', { method: 'POST', headers, body: form })
  expect(upload.ok).toBe(true)
  const { data: image } = await upload.json()
  const scene = (x: number) => ({
    schemaVersion: 1, mode: 'editable', canvas: { width: 800, height: 600 },
    layers: [{ id: 'main' }], assets: [{ hash: image.hash, mime: image.mime, kind: 'image' }],
    objects: [{ id: 'shared-image', type: 'image', layerId: 'main', transform: [1, 0, 0, 1, x, 8],
      geometry: { width: 32, height: 32, assetHash: image.hash }, style: {}, bindings: [], actions: [] }],
  })
  const original = await json(path + '/draft', 'PUT', { expectedVersion: screen.version, scene: scene(0) })
  const head = await json(path)
  const results = await Promise.all(Array.from({ length: 10 }, async (_, i) => {
    const x = 20 * (i + 1)
    const response = await fetch(root + path + '/draft', {
      method: 'PUT', headers: { ...headers, 'Content-Type': 'application/json' },
      body: JSON.stringify({ expectedVersion: head.version, scene: scene(x) }),
    })
    const payload = await response.json()
    return { x, status: response.status, version: payload.data?.versionId }
  }))
  const winners = results.filter(r => r.status === 200)
  expect(winners).toHaveLength(1)
  expect(results.filter(r => r.status === 409)).toHaveLength(9)
  const winner = winners[0]
  const draft = await json(path + '/draft')
  expect(draft.versionId).toBe(winner.version)
  expect(draft.scene.objects[0].transform[4]).toBe(winner.x)
  await json(path + '/publish', 'POST', { expectedVersion: head.version + 1, confirmWarnings: true })
  const published = await json(path)
  expect(published.publishedVersionId).toBe(winner.version)
  await json(path + '/versions/' + original.versionId + '/restore', 'POST', { expectedVersion: published.version })
  expect((await json(path + '/draft')).scene.objects[0].transform[4]).toBe(0)
  const live = await json('/runtime/' + slug + '/scene')
  expect(live.objects[0].transform[4]).toBe(winner.x)
  expect(live.objects[0].geometry.assetHash).toBe(image.hash)
  const asset = await fetch(root + path + '/assets/' + image.hash, { headers })
  expect(asset.ok).toBe(true)
  expect(Buffer.from(await asset.arrayBuffer())).toEqual(png)
})
