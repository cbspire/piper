import type { KeyboardEvent, PointerEvent } from 'react'

export interface Range {
  min: number
  max: number
  initial: number
}

/** Edge between a side panel and the canvas. Lies in the gap and shows itself when it is used. */
export function Resizer({
  side,
  label,
  range,
  width,
  onWidth,
}: {
  /** Where the panel is. */
  side: 'left' | 'right'
  label: string
  range: Range
  width: number
  onWidth: (width: number) => void
}) {
  const set = (next: number) => onWidth(Math.round(Math.min(range.max, Math.max(range.min, next))))
  const grow = side === 'left' ? 1 : -1
  const keys = (event: KeyboardEvent) => {
    const next = {
      ArrowRight: width + 24 * grow,
      ArrowLeft: width - 24 * grow,
      Home: range.min,
      End: range.max,
      Enter: range.initial,
    }[event.key]
    if (next === undefined) return
    event.preventDefault()
    set(next)
  }
  const drag = (event: PointerEvent) => {
    if (!event.currentTarget.hasPointerCapture(event.pointerId)) return
    set(side === 'left' ? event.clientX : window.innerWidth - event.clientX)
  }
  return (
    <div
      role="separator"
      tabIndex={0}
      aria-label={label}
      aria-orientation="vertical"
      aria-valuemin={range.min}
      aria-valuemax={range.max}
      aria-valuenow={width}
      title="Drag to resize, double-click to reset"
      onKeyDown={keys}
      onDoubleClick={() => onWidth(range.initial)}
      onPointerDown={(e) => {
        e.preventDefault()
        e.currentTarget.setPointerCapture(e.pointerId)
      }}
      onPointerMove={drag}
      className="group relative w-2 shrink-0 cursor-col-resize touch-none outline-none"
    >
      <span className="absolute inset-y-3 left-1/2 w-0.5 -translate-x-1/2 rounded-full transition-colors duration-100 group-hover:bg-field group-focus-visible:bg-text group-active:bg-text" />
    </div>
  )
}
