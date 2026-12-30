import type { Band, Rect } from '../api/types'

/**
 * Both screenshots are drawn on one shared vertical axis, like the rows of a
 * split diff: a strip that exists on one side only leaves a gap on the other.
 * Equal content therefore has the same y on both sides, and synchronised
 * scrolling is a plain copy of the scroll offset.
 */
export type SideName = 'reference' | 'target'

export interface Strip {
  /** Position on the shared axis, CSS px. */
  y: number
  h: number
  /** Position in each page, or -1 when the strip is not there. */
  reference: number
  target: number
}

export interface Slice {
  y: number
  h: number
  /** Position in the page, or -1 for a gap. */
  source: number
}

export interface Axis {
  height: number
  strips: Strip[]
}

/** Builds the shared axis. Tolerates bands that leave holes, overlap or stop early. */
export function buildAxis(bands: Band[], referenceHeight: number, targetHeight: number): Axis {
  const strips: Strip[] = []
  let y = 0
  let ref = 0
  let tgt = 0
  const push = (reference: number, target: number, h: number) => {
    if (h <= 0) return
    strips.push({ y, h, reference, target })
    y += h
    if (reference >= 0) ref = reference + h
    if (target >= 0) tgt = target + h
  }

  for (const band of bands) {
    const onReference = band.referenceY >= 0
    const onTarget = band.targetY >= 0
    if (!onReference && !onTarget) continue
    // Drop what an earlier band already covered.
    const covered = Math.max(onReference ? ref - band.referenceY : 0, onTarget ? tgt - band.targetY : 0, 0)
    const start = { reference: band.referenceY + covered, target: band.targetY + covered }
    let h = band.h - covered
    if (onReference) h = Math.min(h, referenceHeight - start.reference)
    if (onTarget) h = Math.min(h, targetHeight - start.target)
    if (h <= 0) continue
    if (onReference) push(ref, -1, start.reference - ref)
    if (onTarget) push(-1, tgt, start.target - tgt)
    push(onReference ? start.reference : -1, onTarget ? start.target : -1, h)
  }

  const rest = Math.min(referenceHeight - ref, targetHeight - tgt)
  push(ref, tgt, rest)
  push(ref, -1, referenceHeight - ref)
  push(-1, tgt, targetHeight - tgt)
  return { height: y, strips }
}

/** The strips of one side with contiguous ones joined, so an image is cut only where a gap opens. */
export function slicesOf(axis: Axis, side: SideName): Slice[] {
  const slices: Slice[] = []
  for (const strip of axis.strips) {
    const source = strip[side]
    const last = slices.at(-1)
    const joins =
      last &&
      (source < 0 ? last.source < 0 : last.source >= 0 && Math.abs(last.source + last.h - source) < 0.01)
    if (joins) last.h += strip.h
    else slices.push({ y: strip.y, h: strip.h, source })
  }
  return slices
}

/** Position on the shared axis of a y in one page. */
export function toAxis(axis: Axis, side: SideName, y: number): number {
  let end = 0
  for (const strip of axis.strips) {
    const source = strip[side]
    if (source < 0) continue
    if (y < source) return strip.y
    if (y < source + strip.h) return strip.y + (y - source)
    end = strip.y + strip.h
  }
  return end
}

/** Position in one page of a y on the shared axis. Inside a gap, the place where the gap opens. */
export function fromAxis(axis: Axis, side: SideName, y: number): number {
  let end = 0
  for (const strip of axis.strips) {
    const source = strip[side]
    if (y < strip.y) break
    if (source < 0) continue
    end = source + Math.min(y - strip.y, strip.h)
  }
  return end
}

export function mapY(axis: Axis, from: SideName, to: SideName, y: number): number {
  return fromAxis(axis, to, toAxis(axis, from, y))
}

/** A rectangle of one page placed on the shared axis. */
export function rectToAxis(axis: Axis, side: SideName, rect: Rect): Rect {
  const top = toAxis(axis, side, rect.y)
  // The bottom edge is exclusive: map the last pixel, or a gap that follows would be included.
  const bottom = rect.h > 0 ? toAxis(axis, side, rect.y + rect.h - 0.001) + 0.001 : top
  return { x: rect.x, y: top, w: rect.w, h: Math.max(0, bottom - top) }
}
