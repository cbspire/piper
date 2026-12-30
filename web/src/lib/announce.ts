import { useSyncExternalStore } from 'react'

// One polite live region for the whole app, so that messages are not lost when
// the component that caused them goes away.
let message = ''
const listeners = new Set<() => void>()

export function announce(text: string) {
  // A trailing no-break space makes a repeated message a new one.
  message = text === message ? `${text}\u00a0` : text
  listeners.forEach((l) => l())
}

export const useAnnouncement = () =>
  useSyncExternalStore(
    (l) => {
      listeners.add(l)
      return () => listeners.delete(l)
    },
    () => message,
  )
