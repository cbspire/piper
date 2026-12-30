import type { Rect } from '../api/types'

/** Which boxes the canvas shows. */
export type BoxMode = 'all' | 'selected' | 'none'
export const BOX_MODES: BoxMode[] = ['all', 'selected', 'none']
export const BOX_NAME: Record<BoxMode, string> = { all: 'All', selected: 'Selected only', none: 'None' }
export const BOX_LABEL: Record<BoxMode, string> = {
  all: 'Boxes: all',
  selected: 'Boxes: selected only',
  none: 'Boxes: none',
}

/** Over this number of boxes only the important ones keep their number. */
export const MANY_BOXES = 40

/** Boxes that start this close to the top have their label inside. */
export const isAtTop = (rect: Rect) => rect.y < 40

const HEIGHT = 16
const STEP = Math.log(1.1)

/** Zoom in steps of 10%, rounded down: labels that do not collide at a zoom do not collide above it. */
export const zoomStep = (zoom: number) => Math.floor(Math.log(zoom) / STEP + 1e-9)
export const stepZoomValue = (step: number) => Math.exp(step * STEP)

/** The labels that fit, taken in order: one that would cover an earlier one is left out. */
export function fitLabels(items: { id: string; text: string; rect: Rect }[], zoom: number): Set<string> {
  const taken: Rect[] = []
  const shown = new Set<string>()
  for (const { id, text, rect } of items) {
    const label = {
      x: rect.x * zoom - 1,
      y: rect.y * zoom - (isAtTop(rect) ? 0 : HEIGHT),
      w: Math.max(18, text.length * 6.5 + 10),
      h: HEIGHT,
    }
    const collides = taken.some(
      (t) => label.x < t.x + t.w && t.x < label.x + label.w && label.y < t.y + t.h && t.y < label.y + label.h,
    )
    if (collides) continue
    taken.push(label)
    shown.add(id)
  }
  return shown
}
