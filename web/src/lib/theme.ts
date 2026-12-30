import { useSyncExternalStore } from 'react'

export type Theme = 'system' | 'light' | 'dark'
const KEY = 'piper-theme'

const listeners = new Set<() => void>()
const meta = () => document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]')

function read(): Theme {
  const content = meta()?.content
  return content === 'light' || content === 'dark' ? content : 'system'
}

function apply(theme: Theme) {
  const element = meta()
  if (element) element.content = theme === 'system' ? 'light dark' : theme
  listeners.forEach((l) => l())
}

export function setTheme(theme: Theme) {
  try {
    if (theme === 'system') localStorage.removeItem(KEY)
    else localStorage.setItem(KEY, theme)
  } catch {
    // Storage is blocked: the choice lasts until the page is closed.
  }
  apply(theme)
}

window.addEventListener('storage', (event) => {
  if (event.key !== KEY) return
  apply(event.newValue === 'light' || event.newValue === 'dark' ? event.newValue : 'system')
})

export function useTheme(): Theme {
  return useSyncExternalStore((listener) => {
    listeners.add(listener)
    return () => listeners.delete(listener)
  }, read)
}
