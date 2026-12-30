import type { ElementRef, Finding, Rect, Region, Report } from '../api/types'
import { buildAxis, rectToAxis, type Axis, type SideName } from '../lib/bands'

export type ViewMode = 'side' | 'slider' | 'overlay' | 'diff' | 'heatmap'
export const VIEWS: { value: ViewMode; label: string }[] = [
  { value: 'side', label: 'Side by side' },
  { value: 'slider', label: 'Slider' },
  { value: 'overlay', label: 'Overlay' },
  { value: 'diff', label: 'Difference' },
  { value: 'heatmap', label: 'Heatmap' },
]
export const parseView = (value: string | null): ViewMode | null =>
  VIEWS.find((v) => v.value === value)?.value ?? null

export type Selection =
  | { kind: 'finding'; id: string }
  | { kind: 'unmatched'; index: number }
  | { kind: 'note'; index: number }
  | { kind: 'combined' }
  | { kind: 'region'; index: number }
  | { kind: 'suppressed'; index: number }

/** Rectangles on the shared axis; a side is missing when nothing is there. */
export interface Placed {
  reference?: Rect
  target?: Rect
}

export interface PageSize {
  w: number
  h: number
}

export interface Geometry {
  axis: Axis
  reference: PageSize
  target: PageSize
  width: number
}

export function geometryOf(report: Report): Geometry {
  const dpr = report.options.viewport.dpr || 1
  const reference = { w: report.reference.width / dpr, h: report.reference.height / dpr }
  const target = { w: report.target.width / dpr, h: report.target.height / dpr }
  return {
    axis: buildAxis(report.bands, reference.h, target.h),
    reference,
    target,
    width: Math.max(reference.w, target.w, 1),
  }
}

export function union(rects: (Rect | undefined)[]): Rect | undefined {
  const all = rects.filter((r) => r !== undefined)
  if (!all.length) return undefined
  const x = Math.min(...all.map((r) => r.x))
  const y = Math.min(...all.map((r) => r.y))
  return {
    x,
    y,
    w: Math.max(...all.map((r) => r.x + r.w)) - x,
    h: Math.max(...all.map((r) => r.y + r.h)) - y,
  }
}

const hasArea = (rect?: Rect): rect is Rect => !!rect && rect.w > 0 && rect.h > 0

function place(
  axis: Axis,
  side: SideName,
  element: ElementRef | undefined,
  regions: Region[],
): Rect | undefined {
  const own = element?.rect
  const rect = hasArea(own) ? own : union(regions.map((r) => r[side]))
  return rect && rectToAxis(axis, side, rect)
}

export function placeFinding(axis: Axis, finding: Finding, regions: Map<string, Region>): Placed {
  const own = finding.regions.map((id) => regions.get(id)).filter((r) => r !== undefined)
  return {
    reference: place(axis, 'reference', finding.reference, own),
    target: place(axis, 'target', finding.target, own),
  }
}

export function placeRegions(axis: Axis, ids: string[], regions: Map<string, Region>): Placed[] {
  return ids.flatMap((id) => {
    const region = regions.get(id)
    if (!region) return []
    return {
      reference: hasArea(region.reference) ? rectToAxis(axis, 'reference', region.reference) : undefined,
      target: hasArea(region.target) ? rectToAxis(axis, 'target', region.target) : undefined,
    }
  })
}

export function placePair(axis: Axis, pair: { reference?: ElementRef; target?: ElementRef }): Placed {
  return {
    reference: place(axis, 'reference', pair.reference, []),
    target: place(axis, 'target', pair.target, []),
  }
}
