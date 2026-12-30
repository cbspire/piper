import { useSyncExternalStore } from 'react'

const EVENT = 'piper:navigate'

function subscribe(listener: () => void) {
  window.addEventListener('popstate', listener)
  window.addEventListener(EVENT, listener)
  return () => {
    window.removeEventListener('popstate', listener)
    window.removeEventListener(EVENT, listener)
  }
}

export function navigate(url: string, replace = false) {
  if (replace) history.replaceState(null, '', url)
  else history.pushState(null, '', url)
  window.dispatchEvent(new Event(EVENT))
}

/** Changes one search parameter in place; null removes it. */
export function setParam(name: string, value: string | null) {
  const url = new URL(location.href)
  if (value === null) url.searchParams.delete(name)
  else url.searchParams.set(name, value)
  if (url.href !== location.href) navigate(url.pathname + url.search, true)
}

export const usePath = () => useSyncExternalStore(subscribe, () => location.pathname)
export const useParam = (name: string) =>
  useSyncExternalStore(subscribe, () => new URLSearchParams(location.search).get(name))

export type Route = { name: 'home' } | { name: 'comparison'; id: string } | { name: 'not-found' }

export function parseRoute(path: string): Route {
  if (path === '/') return { name: 'home' }
  const match = /^\/c\/([^/]+)\/?$/.exec(path)
  if (match?.[1]) {
    try {
      return { name: 'comparison', id: decodeURIComponent(match[1]) }
    } catch {
      return { name: 'not-found' }
    }
  }
  return { name: 'not-found' }
}
