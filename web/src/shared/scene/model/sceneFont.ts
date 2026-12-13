// Keep the source family first; the bundled CJK font is only a fallback.
const digitsFamily = 'Mini SCADA Digits'
const family = /^[\p{L}\p{N} _-]{1,80}$/u
export function sceneFontFamily(value: unknown): string {
  const fallback = '"Mini SCADA CJK", sans-serif'
  return typeof value === 'string' && family.test(value) && value !== 'sans-serif'
    ? `"${value}", ${fallback}` : 'sans-serif, "Mini SCADA CJK"'
}

// Canvas text has no font-variant-numeric setting. Use an explicit face
// backed by the tabular digits of the existing bundled font; its CSS Unicode
// range preserves the selected family for every letter/unit outside it.
export function sceneReadoutFont(value: unknown, numeric: boolean): string {
 return numeric ? `"${digitsFamily}", ${sceneFontFamily(value)}` : sceneFontFamily(value)
}

// Canvas does not repaint when a webfont arrives. Each mounted surface
// listens for the compact font and any later glyph fallback, even if the
// diagram containing those glyphs is opened after the initial render.
export function watchSceneFonts(repaint: () => void, includeDigits = false): () => void {
  if (typeof document === 'undefined' || !document.fonts?.load) return () => {}
  const fonts = document.fonts
  const onLoaded = (event: FontFaceSetLoadEvent) => {
    if (event.fontfaces.some(face => {
      const name=face.family.replace(/["']/g, '')
      return name === 'Mini SCADA CJK' || includeDigits && name === digitsFamily
    })) repaint()
  }
  fonts.addEventListener?.('loadingdone', onLoaded)
  void fonts.load('16px "Mini SCADA CJK"', '中文').catch(() => undefined)
  return () => fonts.removeEventListener?.('loadingdone', onLoaded)
}
