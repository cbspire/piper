import type { LucideIcon } from 'lucide-react'
import { lazy, Suspense, useEffect } from 'react'
import { useEvent } from '../lib/hooks'

const CommandDialog = lazy(() => import('./CommandDialog'))

export interface Action {
  id: string
  group: string
  label: string
  icon: LucideIcon
  keys?: string
  /** Other words that find it. */
  words?: string[]
  disabled?: boolean
  run: () => void
}

export const MOD = /Mac|iP(hone|ad)/.test(navigator.userAgent) ? '⌘' : 'Ctrl '

/** Every action of the screen, by name. */
export function Palette({
  actions,
  open,
  onOpen,
}: {
  actions: Action[]
  open: boolean
  onOpen: (open: boolean) => void
}) {
  const toggle = useEvent(() => onOpen(!open))
  useEffect(() => {
    const listen = (event: KeyboardEvent) => {
      if (
        event.key.toLowerCase() !== 'k' ||
        !(event.metaKey || event.ctrlKey) ||
        event.shiftKey ||
        event.altKey
      )
        return
      event.preventDefault()
      toggle()
    }
    window.addEventListener('keydown', listen)
    return () => window.removeEventListener('keydown', listen)
  }, [toggle])
  if (!open) return null
  return (
    <Suspense>
      <CommandDialog actions={actions} onClose={() => onOpen(false)} />
    </Suspense>
  )
}
