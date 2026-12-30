import { useSyncExternalStore } from 'react'
import { clampZoom, fitZoom, stepZoom } from '../lib/zoom'

export interface Anchor {
  /** Pointer position inside the pane; the centre of the pane when absent. */
  x: number
  y: number
}

type Change = (from: number, to: number, anchor?: Anchor) => void

/** Zoom lives outside React: the canvas applies it to one custom property, the toolbar only shows it. */
export class ZoomStore {
  value = 1
  fit = true
  private pane = 0
  private page = 0
  private labels = new Set<() => void>()
  private apply: Change = () => undefined

  /** The canvas registers how a change is applied. */
  connect(apply: Change) {
    this.apply = apply
  }

  subscribe = (listener: () => void) => {
    this.labels.add(listener)
    return () => {
      this.labels.delete(listener)
    }
  }
  read = () => `${Math.round(this.value * 100)}|${this.fit}`

  measure(paneWidth: number, pageWidth: number) {
    this.pane = paneWidth
    this.page = pageWidth
    if (this.fit && paneWidth > 0) this.change(fitZoom(paneWidth, pageWidth), true, { x: 0, y: 0 })
  }
  toFit() {
    this.change(fitZoom(this.pane, this.page), true)
  }
  to(value: number, anchor?: Anchor) {
    this.change(clampZoom(value), false, anchor)
  }
  step(direction: 1 | -1) {
    this.to(stepZoom(this.value, direction))
  }

  private change(to: number, fit: boolean, anchor?: Anchor) {
    const from = this.value
    this.value = to
    this.fit = fit
    this.apply(from, to, anchor)
    this.labels.forEach((l) => l())
  }
}

export function useZoomLabel(store: ZoomStore): { percent: string; fit: boolean } {
  const [percent, fit] = useSyncExternalStore(store.subscribe, store.read).split('|')
  return { percent: `${percent}%`, fit: fit === 'true' }
}
