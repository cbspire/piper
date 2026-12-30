import { CircleQuestionMark, Monitor, Moon, Sun } from 'lucide-react'
import type { MouseEvent, ReactNode } from 'react'
import { navigate } from '../lib/router'
import { setTheme, useTheme, type Theme } from '../lib/theme'
import { cx, IconButton } from './ui'

const THEMES: { value: Theme; label: string; icon: typeof Sun }[] = [
  { value: 'system', label: 'System theme', icon: Monitor },
  { value: 'light', label: 'Light theme', icon: Sun },
  { value: 'dark', label: 'Dark theme', icon: Moon },
]

export function Header({ children, onHelp }: { children?: ReactNode; onHelp: () => void }) {
  const theme = useTheme()
  const home = (event: MouseEvent) => {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) return
    event.preventDefault()
    navigate('/')
  }
  return (
    <header className="flex h-11 shrink-0 items-center gap-4 border-b px-3">
      <a
        href="/"
        onClick={home}
        aria-label="Piper, new comparison"
        className="flex items-baseline text-lg font-semibold"
      >
        Piper
        <span aria-hidden className="ml-0.5 size-1.5 bg-accent" />
      </a>
      <div className="min-w-0 flex-1">{children}</div>
      <div className="flex items-center">
        <fieldset className="flex">
          <legend className="sr-only">Theme</legend>
          {THEMES.map(({ value, label, icon: Icon }) => (
            <label
              key={value}
              title={label}
              className={cx(
                'flex size-7 cursor-pointer items-center justify-center has-focus-visible:outline-2 has-focus-visible:outline-accent',
                theme === value ? 'bg-hover' : 'text-muted hover:bg-hover',
              )}
            >
              <input
                type="radio"
                name="theme"
                className="sr-only"
                aria-label={label}
                checked={theme === value}
                onChange={() => setTheme(value)}
              />
              <Icon size={14} strokeWidth={1.75} aria-hidden />
            </label>
          ))}
        </fieldset>
        <IconButton
          icon={CircleQuestionMark}
          label="Keyboard shortcuts"
          hint="?"
          onClick={onHelp}
          className="ml-1"
        />
      </div>
    </header>
  )
}
