export const MIN_ZOOM = 0.05
export const MAX_ZOOM = 8
const STEPS = [0.05, 0.1, 0.25, 0.33, 0.5, 0.67, 0.75, 1, 1.5, 2, 3, 4, 6, 8]

export const clampZoom = (zoom: number) => Math.min(MAX_ZOOM, Math.max(MIN_ZOOM, zoom))

/** Fits the width. Small viewports stay at their real size. */
export function fitZoom(paneWidth: number, pageWidth: number): number {
  if (paneWidth <= 0 || pageWidth <= 0) return 1
  return clampZoom(Math.min(1, paneWidth / pageWidth))
}

export function stepZoom(zoom: number, direction: 1 | -1): number {
  const next = direction > 0 ? STEPS.find((s) => s > zoom * 1.01) : STEPS.findLast((s) => s < zoom * 0.99)
  return next ?? (direction > 0 ? MAX_ZOOM : MIN_ZOOM)
}

export function wheelZoom(zoom: number, deltaY: number, deltaMode: number): number {
  const pixels = deltaMode === 1 ? deltaY * 16 : deltaMode === 2 ? deltaY * 400 : deltaY
  // One notch of a mouse is about 100 px; a trackpad pinch sends small deltas.
  return clampZoom(zoom * Math.exp(-Math.max(-120, Math.min(120, pixels)) * 0.004))
}

/** Left margin of a page centred in its pane, 0 when it overflows. */
export const pageOffset = (paneWidth: number, pageWidth: number, zoom: number) =>
  Math.max(0, (paneWidth - pageWidth * zoom) / 2)

export interface ZoomInput {
  scrollLeft: number
  scrollTop: number
  /** Pointer position inside the pane. */
  x: number
  y: number
  paneWidth: number
  pageWidth: number
  from: number
  to: number
}

/** Scroll offsets that keep the page point under the pointer where it is. */
export function zoomAround(i: ZoomInput): { left: number; top: number } {
  const pageX = (i.scrollLeft + i.x - pageOffset(i.paneWidth, i.pageWidth, i.from)) / i.from
  const pageY = (i.scrollTop + i.y) / i.from
  return {
    left: Math.max(0, pageX * i.to + pageOffset(i.paneWidth, i.pageWidth, i.to) - i.x),
    top: Math.max(0, pageY * i.to - i.y),
  }
}

/** Where the slider sits in the pane, and how much of the page it uncovers. */
export function sliderGeometry(
  fraction: number,
  paneWidth: number,
  pageWidth: number,
  zoom: number,
  scrollLeft: number,
): { handle: number; clip: number } {
  const start = pageOffset(paneWidth, pageWidth, zoom) - scrollLeft
  const left = Math.max(0, start)
  const right = Math.min(paneWidth, start + pageWidth * zoom)
  const handle = left + (right - left) * fraction
  return { handle, clip: handle - start }
}
