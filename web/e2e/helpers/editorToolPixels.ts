import { expect, type Locator } from '@playwright/test'

// Sample the actual editor backing store. Coordinates are local to the
// document overlay, independent of margins, scrolling, zoom and the DPR.
export async function toolChanges(overlay: Locator, points: number[][]) {
  const read = () => overlay.evaluate((el, points) => {
    const sheet = el.closest('.canvas-sizer')!
    const canvases = sheet.querySelectorAll<HTMLCanvasElement>('canvas')
    if (canvases.length !== 1) throw Error('tool must share one Leafer surface')
    const canvas = canvases[0], ctx = canvas.getContext('2d')!
    const box = el.getBoundingClientRect(), target = canvas.getBoundingClientRect()
    const scale = box.width / (el as HTMLElement).offsetWidth
    return points.map(([x, y, radius = 4]) => {
      const px = Math.round((box.left + x * scale - target.left) * canvas.width / target.width)
      const py = Math.round((box.top + y * scale - target.top) * canvas.height / target.height)
      if (px < radius || py < radius || px + radius >= canvas.width || py + radius >= canvas.height) {
        throw Error('offscreen pixel probe')
      }
      const buffer = ctx.getImageData(px - radius, py - radius, 2 * radius + 1, 2 * radius + 1).data
      return Array.from(buffer).join(',')
    })
  }, points)
  const original = await read()
  return async (expected: boolean[]) => {
    await expect.poll(async () => (await read()).map((s, i) => s !== original[i])).toEqual(expected)
  }
}

export async function readToolRoute(overlay: Locator) {
  const raw = await overlay.getAttribute('aria-description')
  if (!raw?.startsWith('路径：')) throw Error('missing preview coordinates')
  return raw.slice(3).split(' ').map(pair => pair.split(',').map(Number))
}
