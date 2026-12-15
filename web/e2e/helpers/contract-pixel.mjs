import { chromium } from '@playwright/test'
import { readFileSync } from 'node:fs'

// Invoked only by the disposable Go contract test. Never echo page/URL data:
// runtime bootstrapping uses a short-lived, screen-scoped fragment.
let browser
try {
  const { origin, token, point, version, value } = JSON.parse(readFileSync(0, 'utf8'))
  if (!/^http:\/\/127\.0\.0\.1:\d{1,5}$/.test(origin) || !/^[0-9a-f]{64}$/.test(token) ||
      !/^[0-9a-f]{32}$/.test(version) || !/^[0-9a-f]{32}$/.test(point) || ![2, 12].includes(value)) {
    throw new Error('fixture')
  }
  browser = await chromium.launch({
    executablePath: process.env.PLAYWRIGHT_CHROMIUM_EXECUTABLE_PATH || undefined,
  })
  const page = await browser.newPage({ viewport: { width: 640, height: 420 }, deviceScaleFactor: 1 })
  await page.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
  const path = '/api/v1/runtime/sample-contract/scene'
  const scene = page.waitForResponse(r => new URL(r.url()).pathname === path)
  await page.goto(origin + '/view/sample-contract#token=' + token)
  const response = await scene
  if (!response.ok() || response.headers()['x-scene-version'] !== version) throw new Error('version')
  const { objects } = (await response.json()).data
  if (objects.length !== 1 || objects[0].id !== 'marker' || objects[0].bindings[0].pointIds[0] !== point) throw new Error('binding')
  const expected = value === 12 ? [171, 35, 72, 255] : [20, 117, 85, 255]
  await page.waitForFunction(expected => {
    const canvas = document.querySelector('.runtime[data-connection="live"] .viewer .canvas canvas')
    if (!canvas?.width || !canvas.height) return false
    const pixel = canvas.getContext('2d').getImageData(canvas.width >> 1, canvas.height >> 1, 1, 1).data
    return expected.every((v, i) => v === pixel[i])
  }, expected, { timeout: 15_000 })
  process.stdout.write('ok')
} catch {
  process.exitCode = 1
} finally {
  await browser?.close()
}
