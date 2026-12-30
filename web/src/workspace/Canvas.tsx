import {
  memo,
  useEffect,
  useImperativeHandle,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type CSSProperties,
  type KeyboardEvent,
  type PointerEvent,
  type ReactNode,
  type Ref,
} from 'react'
import { artifactUrl } from '../api/client'
import type { ArtifactName, Finding, Rect, Report } from '../api/types'
import { cx } from '../components/ui'
import { rectToAxis, slicesOf, type SideName, type Slice } from '../lib/bands'
import { px } from '../lib/format'
import { prefersReducedMotion, useEvent } from '../lib/hooks'
import { pageOffset, sliderGeometry, wheelZoom, zoomAround } from '../lib/zoom'
import { union, type Geometry, type PageSize, type Placed, type ViewMode } from './geometry'
import { fitLabels, isAtTop, MANY_BOXES, stepZoomValue, zoomStep, type BoxMode } from './labels'
import type { Anchor, ZoomStore } from './zoomStore'

export interface CanvasHandle {
  /** Scrolls to an element and fits the canvas first, in case a panel has just opened. */
  reveal: (placed: Placed) => void
}

interface Props {
  ref?: Ref<CanvasHandle>
  report: Report
  geometry: Geometry
  view: ViewMode
  zoom: ZoomStore
  findings: Finding[]
  placed: Map<string, Placed>
  selectedId: string | null
  /** Finding pointed at in the list. */
  previewId: string | null
  /** Element highlighted without being a finding, e.g. an unmatched one. */
  extra?: Placed
  occurrences: Placed[]
  /** Regions of the selection, when it has several. */
  regions: Placed[]
  boxes: BoxMode
  onSelect: (id: string) => void
}

type Vars = CSSProperties & Record<`--${string}`, string | number>
const at = (r: Rect): Vars => ({ '--x': r.x, '--y': r.y, '--w': r.w, '--h': r.h })
const LABEL: Record<SideName, string> = { reference: 'Reference', target: 'Target' }
const SIDES = ['reference', 'target'] as const

export function Canvas({ ref, report, geometry, view, zoom, boxes, ...marks }: Props) {
  const root = useRef<HTMLDivElement>(null)
  const first = useRef<HTMLDivElement>(null)
  const second = useRef<HTMLDivElement>(null)
  const handle = useRef<HTMLDivElement>(null)
  /** Top and horizontal centre of the visible area in page px, kept while the view changes. */
  const position = useRef<{ top: number; centre: number }>(null)
  const pending = useRef<Placed | null>(null)
  const [fraction, setFraction] = useState(0.5)
  const [opacity, setOpacity] = useState(50)
  const split = view === 'side'

  const updateSlider = useEvent(() => {
    const pane = first.current
    if (!pane || !handle.current) return
    const g = sliderGeometry(fraction, pane.clientWidth, geometry.width, zoom.value, pane.scrollLeft)
    handle.current.style.transform = `translateX(${g.handle}px)`
    pane.style.setProperty('--clip', `${g.clip}px`)
  })

  const applyZoom = useEvent((from: number, to: number, anchor?: Anchor) => {
    const element = root.current
    const pane = first.current
    if (!element || !pane) return
    const next = zoomAround({
      scrollLeft: pane.scrollLeft,
      scrollTop: pane.scrollTop,
      x: anchor?.x ?? pane.clientWidth / 2,
      y: anchor?.y ?? pane.clientHeight / 2,
      paneWidth: pane.clientWidth,
      pageWidth: geometry.width,
      from,
      to,
    })
    element.style.setProperty('--z', String(to))
    element.dataset.pixelated = String(to >= 2)
    first.current?.scrollTo({ ...next, behavior: 'instant' })
    second.current?.scrollTo({ ...next, behavior: 'instant' })
    updateSlider()
  })

  const reveal = useEvent((placed: Placed) => {
    const pane = first.current
    const rect = union([placed.reference, placed.target])
    if (!pane || !rect) return
    // Hidden behind another tab on a small screen: wait until it has a size.
    if (pane.clientWidth === 0) {
      pending.current = placed
      return
    }
    pending.current = null
    const z = zoom.value
    const { clientWidth: width, clientHeight: height } = pane
    const top = rect.h * z < height * 0.8 ? (rect.y + rect.h / 2) * z - height / 2 : rect.y * z - 32
    const start = pageOffset(width, geometry.width, z) + rect.x * z
    const visible = start >= pane.scrollLeft && start + rect.w * z <= pane.scrollLeft + width
    const centred = rect.w * z < width ? start + (rect.w * z) / 2 - width / 2 : start - 16
    const near = Math.abs(top - pane.scrollTop) < height * 2
    // The other pane follows through the scroll event.
    pane.scrollTo({
      top,
      left: visible ? pane.scrollLeft : centred,
      behavior: near && !prefersReducedMotion() ? 'smooth' : 'instant',
    })
  })

  const measure = useEvent(() => {
    const pane = first.current
    if (!pane || pane.clientWidth === 0) return
    zoom.measure(pane.clientWidth, geometry.width)
    updateSlider()
    if (pending.current) reveal(pending.current)
  })

  useImperativeHandle(ref, () => ({
    reveal(placed) {
      measure()
      reveal(placed)
    },
  }))

  useLayoutEffect(updateSlider, [fraction, updateSlider])

  useLayoutEffect(() => {
    zoom.connect(applyZoom)
    root.current?.style.setProperty('--z', String(zoom.value))
    const last = position.current
    measure()
    if (last)
      for (const pane of [first.current, second.current])
        pane?.scrollTo({
          top: last.top * zoom.value,
          left:
            last.centre * zoom.value +
            pageOffset(pane.clientWidth, geometry.width, zoom.value) -
            pane.clientWidth / 2,
          behavior: 'instant',
        })
    updateSlider()
    const observer = new ResizeObserver(measure)
    if (first.current) observer.observe(first.current)
    return () => observer.disconnect()
  }, [view, zoom, geometry.width, applyZoom, measure, updateSlider])

  // Synchronised scrolling. Both panes have the same axis, so the offset is
  // copied; the echo of a copied offset is recognised by its value.
  useEffect(() => {
    const a = first.current
    const b = second.current
    if (!a) return
    const abort = new AbortController()
    const expected = new Map<HTMLElement, { top: number; left: number }>()
    const follow = (from: HTMLElement, to: HTMLElement | null) => () => {
      if (from.clientWidth === 0) return
      const offset = pageOffset(from.clientWidth, geometry.width, zoom.value)
      position.current = {
        top: from.scrollTop / zoom.value,
        centre: (from.scrollLeft + from.clientWidth / 2 - offset) / zoom.value,
      }
      updateSlider()
      if (!to) return
      const echo = expected.get(from)
      if (echo && Math.abs(echo.top - from.scrollTop) <= 1 && Math.abs(echo.left - from.scrollLeft) <= 1)
        return
      expected.delete(from)
      if (to.scrollTop === from.scrollTop && to.scrollLeft === from.scrollLeft) return
      to.scrollTo({ top: from.scrollTop, left: from.scrollLeft, behavior: 'instant' })
      expected.set(to, { top: to.scrollTop, left: to.scrollLeft })
    }
    const wheel = (event: WheelEvent) => {
      if (!event.ctrlKey && !event.metaKey) return
      event.preventDefault()
      const box = (event.currentTarget as HTMLElement).getBoundingClientRect()
      zoom.to(wheelZoom(zoom.value, event.deltaY, event.deltaMode), {
        x: event.clientX - box.left,
        y: event.clientY - box.top,
      })
    }
    const listen = (pane: HTMLElement, other: HTMLElement | null) => {
      pane.addEventListener('scroll', follow(pane, other), { passive: true, signal: abort.signal })
      pane.addEventListener('wheel', wheel, { passive: false, signal: abort.signal })
    }
    listen(a, b)
    if (b) listen(b, a)
    return () => abort.abort()
  }, [split, zoom, geometry.width, updateSlider])

  const axis = geometry.axis
  const slices = useMemo(
    () => ({ reference: slicesOf(axis, 'reference'), target: slicesOf(axis, 'target') }),
    [axis],
  )
  const ignored = useMemo(
    () => report.ignored.map((r) => rectToAxis(axis, 'reference', r)),
    [axis, report.ignored],
  )
  const stage: Vars = { '--w': geometry.width, '--h': axis.height }

  const layer = (side: SideName, artifact: ArtifactName, alt: string, gaps = true) => (
    <Layer
      key={artifact}
      src={artifactUrl(report.id, artifact)}
      alt={alt}
      page={geometry[side]}
      width={geometry.width}
      slices={slices[side]}
      gap={gaps ? `Only in the ${side === 'reference' ? 'target' : 'reference'}` : ''}
    />
  )
  const overlays = (side: SideName | 'both') => (
    <>
      {boxes === 'all' &&
        side !== 'target' &&
        ignored.map((r, i) => (
          <div
            key={i}
            className="placed border border-dashed border-control bg-surface/70"
            style={at(r)}
            title="Ignored area"
          />
        ))}
      <Marks {...marks} zoom={zoom} boxes={boxes} side={side} />
    </>
  )
  const fractionAt = (clientX: number) => {
    const pane = first.current
    if (!pane) return 0.5
    const start = pageOffset(pane.clientWidth, geometry.width, zoom.value) - pane.scrollLeft
    const left = Math.max(0, start)
    const right = Math.min(pane.clientWidth, start + geometry.width * zoom.value)
    return right > left ? (clientX - pane.getBoundingClientRect().left - left) / (right - left) : 0.5
  }

  return (
    <div ref={root} className="flex h-full min-h-0 flex-col bg-surface">
      <div
        className={cx('grid min-h-7 shrink-0 items-center border-b bg-bg text-sm', split && 'grid-cols-2')}
      >
        {split ? (
          SIDES.map((side) => (
            <p key={side} className="truncate px-2 not-first:border-l">
              <span className="font-medium">{LABEL[side]}</span>{' '}
              <span className="font-mono text-muted">
                {px(geometry[side].w)} × {px(geometry[side].h)}
              </span>
            </p>
          ))
        ) : view === 'overlay' ? (
          <label className="flex items-center gap-2 px-2">
            <span>Reference</span>
            <input
              type="range"
              min={0}
              max={100}
              value={opacity}
              onChange={(e) => setOpacity(Number(e.target.value))}
              aria-label="Opacity of the target"
              aria-valuetext={`${opacity}%`}
              className="w-40"
            />
            <span>Target</span>
            <output className="w-9 text-right font-mono text-muted">{opacity}%</output>
          </label>
        ) : view === 'slider' ? (
          <p className="flex justify-between px-2 font-medium">
            <span>Reference</span>
            <span>Target</span>
          </p>
        ) : (
          <p className="px-2">
            {view === 'diff' ? 'Reference, changed pixels in red.' : 'Reference, density of the changes.'}
            {slices.reference.some((s) => s.source < 0) &&
              ' Strips that exist only in the target are not shown.'}
          </p>
        )}
      </div>

      <div className={cx('relative grid min-h-0 flex-1 grid-rows-[minmax(0,1fr)]', split && 'grid-cols-2')}>
        {split ? (
          SIDES.map((side) => (
            <Pane key={side} ref={side === 'reference' ? first : second} label={LABEL[side]} stage={stage}>
              {layer(side, `${side}.png`, `Screenshot of the ${side}`)}
              {overlays(side)}
            </Pane>
          ))
        ) : (
          <Pane key="single" ref={first} label="Comparison" stage={stage}>
            {view === 'diff' && layer('reference', 'diff.png', 'Reference with the changed pixels in red')}
            {view === 'heatmap' &&
              layer('reference', 'heatmap.png', 'Reference with a heatmap of the changes')}
            {(view === 'slider' || view === 'overlay') && (
              <>
                {layer('reference', 'reference.png', 'Screenshot of the reference')}
                <div
                  className="absolute inset-0"
                  style={
                    view === 'slider' ? { clipPath: 'inset(0 0 0 var(--clip))' } : { opacity: opacity / 100 }
                  }
                >
                  {layer('target', 'target.png', 'Screenshot of the target', view === 'slider')}
                </div>
              </>
            )}
            {overlays('both')}
          </Pane>
        )}
        {view === 'slider' && (
          <SliderHandle ref={handle} value={fraction} onChange={setFraction} toFraction={fractionAt} />
        )}
      </div>
    </div>
  )
}

function Pane({
  ref,
  label,
  stage,
  children,
}: {
  ref: Ref<HTMLDivElement>
  label: string
  stage: Vars
  children: ReactNode
}) {
  return (
    <div
      ref={ref}
      role="region"
      aria-label={`${label} canvas`}
      tabIndex={0}
      className="relative isolate min-w-0 overflow-auto overscroll-contain not-first:border-l focus-visible:-outline-offset-2"
    >
      <div className="stage" style={stage}>
        {children}
      </div>
    </div>
  )
}

/** One screenshot, cut where the other page has content that this one does not. Without a label the cuts stay transparent. */
const Layer = memo(function Layer({
  src,
  alt,
  page,
  width,
  slices,
  gap,
}: {
  src: string
  alt: string
  page: PageSize
  width: number
  slices: Slice[]
  gap: string
}) {
  const [failed, setFailed] = useState(false)
  const image = slices.findIndex((s) => s.source >= 0)
  return slices.map((s, i) =>
    s.source < 0 ? (
      gap && (
        <div
          key={i}
          className="placed overflow-clip border-y border-dashed border-control bg-surface"
          style={at({ x: 0, y: s.y, w: width, h: s.h })}
        >
          {s.h >= 60 && <span className="inline-block px-2 py-1 text-sm text-muted">{gap}</span>}
        </div>
      )
    ) : (
      <div
        key={i}
        className="placed slice"
        style={
          {
            ...at({ x: 0, y: s.y, w: page.w, h: s.h }),
            '--sy': s.source,
            '--iw': page.w,
            '--ih': page.h,
          } as Vars
        }
      >
        {failed ? (
          i === image && <p className="p-3">The image could not be loaded.</p>
        ) : (
          <img
            src={src}
            alt={i === image ? alt : ''}
            draggable={false}
            decoding="async"
            onError={() => setFailed(true)}
          />
        )}
      </div>
    ),
  )
})

type MarksProps = Pick<
  Props,
  | 'zoom'
  | 'findings'
  | 'placed'
  | 'selectedId'
  | 'previewId'
  | 'extra'
  | 'occurrences'
  | 'regions'
  | 'boxes'
  | 'onSelect'
> & { side: SideName | 'both' }

/** Boxes of the differences. The bigger ones are lower, so a nested one can be clicked. */
const Marks = memo(function Marks({
  zoom,
  findings,
  placed,
  selectedId,
  previewId,
  extra,
  occurrences,
  regions,
  boxes,
  side,
  onSelect,
}: MarksProps) {
  const step = useSyncExternalStore(zoom.subscribe, () => zoomStep(zoom.value))
  const [hovered, setHovered] = useState<string | null>(null)
  const [focused, setFocused] = useState<string | null>(null)
  if (boxes === 'none') return null

  const pick = (p?: Placed) => p && (side === 'both' ? union([p.reference, p.target]) : p[side])
  const items = findings
    .filter((f) => boxes === 'all' || f.id === selectedId || f.id === previewId)
    .flatMap((f) => {
      const rect = pick(placed.get(f.id))
      return rect ? [{ f, rect }] : []
    })
  const rank = new Map(
    items.toSorted((a, b) => b.rect.w * b.rect.h - a.rect.w * a.rect.h).map((i, n) => [i.f.id, n + 1]),
  )
  const priority = (f: Finding) =>
    f.id === hovered || f.id === previewId
      ? 0
      : f.id === focused
        ? 1
        : f.id === selectedId
          ? 2
          : f.severity === 'high'
            ? 3
            : 4
  const labels = fitLabels(
    items
      .filter(({ f }) => items.length <= MANY_BOXES || priority(f) < 4)
      .toSorted((a, b) => priority(a.f) - priority(b.f))
      .map(({ f, rect }) => ({ id: f.id, text: f.id.replace(/^f/, ''), rect })),
    stepZoomValue(step),
  )
  // The place of the selection on the side where its element does not exist.
  const selected = selectedId ? placed.get(selectedId) : extra
  const missing =
    selected && side !== 'both' && !selected[side]
      ? selected[side === 'reference' ? 'target' : 'reference']
      : undefined
  const outlined = [...occurrences.map(pick), pick(extra)].filter((r) => r !== undefined)
  return (
    <>
      {outlined.map((r, i) => (
        <div
          key={i}
          className="placed pointer-events-none border-2 border-dashed border-mark outline outline-white/75"
          style={at(r)}
        />
      ))}
      {regions.map((p, i) => {
        const r = pick(p)
        return (
          r && (
            <div
              key={`r${i}`}
              data-region
              className="placed pointer-events-none border border-mark outline outline-white/75"
              style={at(r)}
            />
          )
        )
      })}
      {missing && (
        <div
          className="placed pointer-events-none border border-dashed border-mark outline outline-white/75"
          style={at(missing)}
        />
      )}
      {items.map(({ f, rect }) => (
        <button
          key={f.id}
          type="button"
          aria-pressed={f.id === selectedId}
          aria-label={`${f.id.replace(/^f/, '')}. ${f.title}${side === 'both' ? '' : `, on the ${side}`}`}
          title={f.title}
          data-top={isAtTop(rect)}
          className="placed box"
          style={{ ...at(rect), zIndex: f.id === selectedId ? items.length + 1 : rank.get(f.id) }}
          onClick={() => onSelect(f.id)}
          onPointerEnter={() => setHovered(f.id)}
          onPointerLeave={() => setHovered(null)}
          onFocus={(e) => setFocused(e.currentTarget.matches(':focus-visible') ? f.id : null)}
          onBlur={() => setFocused(null)}
        >
          {labels.has(f.id) && (
            <span aria-hidden className="box-label">
              {f.id.replace(/^f/, '')}
            </span>
          )}
        </button>
      ))}
    </>
  )
})

function SliderHandle({
  ref,
  value,
  onChange,
  toFraction,
}: {
  ref: Ref<HTMLDivElement>
  value: number
  onChange: (fraction: number) => void
  toFraction: (clientX: number) => number
}) {
  const move = (next: number) => onChange(Math.min(1, Math.max(0, next)))
  const keys = (event: KeyboardEvent) => {
    const step = event.shiftKey ? 0.1 : 0.02
    const next = {
      ArrowLeft: value - step,
      ArrowDown: value - step,
      ArrowRight: value + step,
      ArrowUp: value + step,
      PageDown: value - 0.1,
      PageUp: value + 0.1,
      Home: 0,
      End: 1,
    }[event.key]
    if (next === undefined) return
    event.preventDefault()
    move(next)
  }
  const drag = (event: PointerEvent) => {
    if (event.currentTarget.hasPointerCapture(event.pointerId)) move(toFraction(event.clientX))
  }
  const percent = Math.round(value * 100)
  return (
    <div ref={ref} className="pointer-events-none absolute inset-y-0 left-0 z-10 w-0">
      <div className="absolute inset-y-0 -left-px w-0.5 bg-mark outline outline-white/75" />
      <div
        role="slider"
        tabIndex={0}
        aria-label="Boundary between reference and target"
        aria-orientation="horizontal"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
        aria-valuetext={`Reference ${percent}%, target ${100 - percent}%`}
        onKeyDown={keys}
        onPointerDown={(e) => {
          e.preventDefault()
          e.currentTarget.focus({ preventScroll: true })
          e.currentTarget.setPointerCapture(e.pointerId)
        }}
        onPointerMove={drag}
        className="group pointer-events-auto absolute inset-y-0 -left-3 w-6 cursor-ew-resize touch-none outline-none"
      >
        <span className="absolute top-1/2 left-1/2 flex h-10 w-5 -translate-1/2 items-center justify-center gap-0.5 bg-mark outline outline-white/75 group-focus-visible:outline-3 group-focus-visible:outline-white">
          <span className="h-4 w-px bg-white" />
          <span className="h-4 w-px bg-white" />
        </span>
      </div>
    </div>
  )
}
