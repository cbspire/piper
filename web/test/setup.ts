import '@testing-library/jest-dom/vitest'
import { cleanup } from '@testing-library/react'
import { afterEach, beforeEach, vi } from 'vitest'

// What jsdom lacks and the interface uses.
export const media = { width: 1440 }

beforeEach(() => {
  media.width = 1440
  history.replaceState(null, '', '/')
  localStorage.clear()
  document.head.innerHTML = '<meta name="color-scheme" content="light dark"><title>Piper</title>'
  window.matchMedia = (query: string) => {
    const min = /min-width: (\d+)/.exec(query)
    const max = /max-width: (\d+)/.exec(query)
    const matches = min ? media.width >= Number(min[1]) : max ? media.width <= Number(max[1]) : false
    return { matches, addEventListener: () => {}, removeEventListener: () => {} } as unknown as MediaQueryList
  }
  window.ResizeObserver = class {
    observe() {}
    unobserve() {}
    disconnect() {}
  }
  Element.prototype.scrollIntoView = () => {}
  Element.prototype.scrollTo = function (this: Element, options?: ScrollToOptions | number) {
    if (typeof options !== 'object') return
    this.scrollTop = options.top ?? this.scrollTop
    this.scrollLeft = options.left ?? this.scrollLeft
  }
  Object.defineProperty(HTMLElement.prototype, 'clientWidth', { configurable: true, get: () => 720 })
  Object.defineProperty(HTMLElement.prototype, 'clientHeight', { configurable: true, get: () => 600 })
  HTMLDialogElement.prototype.showModal ??= function (this: HTMLDialogElement) {
    this.open = true
  }
  HTMLDialogElement.prototype.close ??= function (this: HTMLDialogElement) {
    this.open = false
    this.dispatchEvent(new Event('close'))
  }
  // jsdom's selector engine may not know :popover-open.
  const query = Document.prototype.querySelector
  vi.spyOn(document, 'querySelector').mockImplementation((selector: string) =>
    selector === ':popover-open' ? null : query.call(document, selector),
  )
})

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})
