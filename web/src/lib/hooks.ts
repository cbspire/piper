import { useCallback, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore } from 'react'

export function useMediaQuery(query: string): boolean {
  const subscribe = useCallback(
    (listener: () => void) => {
      const list = window.matchMedia(query)
      list.addEventListener('change', listener)
      return () => list.removeEventListener('change', listener)
    },
    [query],
  )
  return useSyncExternalStore(subscribe, () => window.matchMedia(query).matches)
}

export const prefersReducedMotion = () => window.matchMedia('(prefers-reduced-motion: reduce)').matches

/** Always calls the last function given, with a stable identity. */
export function useEvent<A extends unknown[], R>(fn: (...args: A) => R): (...args: A) => R {
  const ref = useRef(fn)
  useLayoutEffect(() => {
    ref.current = fn
  })
  return useCallback((...args: A) => ref.current(...args), [])
}

export const isTyping = (target: EventTarget | null) =>
  target instanceof HTMLElement &&
  (target.isContentEditable ||
    target.matches('textarea, select, input:not([type=checkbox], [type=radio], [type=range])'))

const FLOATING = ':is([role="dialog"], [role="menu"])[data-state="open"]'

/** Global single-key shortcuts. Quiet while typing, with modifiers, or while a dialog or menu is open. */
export function useKeys(handler: (key: string, event: KeyboardEvent) => boolean | void) {
  const run = useEvent(handler)
  useEffect(() => {
    const listen = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.ctrlKey || event.metaKey || event.altKey) return
      if (document.querySelector(FLOATING)) return
      if (isTyping(event.target) && event.key !== 'Escape') return
      if (run(event.key, event)) event.preventDefault()
    }
    window.addEventListener('keydown', listen)
    return () => window.removeEventListener('keydown', listen)
  }, [run])
}

/** A value kept in localStorage, e.g. a panel width. */
export function useStored(key: string, initial: number): [number, (value: number) => void] {
  const [value, setValue] = useState(() => {
    try {
      const stored = Number(localStorage.getItem(key) ?? NaN)
      return Number.isFinite(stored) ? stored : initial
    } catch {
      return initial
    }
  })
  const store = useCallback(
    (next: number) => {
      setValue(next)
      try {
        localStorage.setItem(key, String(next))
      } catch {
        // Not persisted.
      }
    },
    [key],
  )
  return [value, store]
}

function execCopy(): boolean {
  try {
    return document.execCommand('copy')
  } catch {
    return false
  }
}

export async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    // navigator.clipboard needs a secure context; Piper is often opened over plain HTTP on a LAN.
    const area = document.createElement('textarea')
    area.value = text
    area.style.position = 'fixed'
    area.style.opacity = '0'
    const focused = document.activeElement
    ;(document.querySelector('[role="dialog"]') ?? document.body).append(area)
    area.select()
    const copied = execCopy()
    area.remove()
    if (focused instanceof HTMLElement) focused.focus()
    return copied
  }
}
