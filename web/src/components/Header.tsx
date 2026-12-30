import { CircleQuestionMark, Command, Monitor, Moon, Sun, SunMoon } from 'lucide-react'
import { useState, type MouseEvent } from 'react'
import { navigate } from '../lib/router'
import { setTheme, useTheme, type Theme } from '../lib/theme'
import { IconButton } from './marks'
import { MOD, Palette, type Action } from './Palette'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from './ui/dropdown-menu'
import { Button } from './ui/button'

export const THEMES: { value: Theme; label: string; icon: typeof Sun }[] = [
  { value: 'system', label: 'System', icon: Monitor },
  { value: 'light', label: 'Light', icon: Sun },
  { value: 'dark', label: 'Dark', icon: Moon },
]

export const themeActions = (): Action[] =>
  THEMES.map(({ value, label, icon }) => ({
    id: `theme-${value}`,
    group: 'Theme',
    label: `${label} theme`,
    icon,
    run: () => setTheme(value),
  }))

export function ThemeItems() {
  return (
    <DropdownMenuRadioGroup value={useTheme()} onValueChange={(value) => setTheme(value as Theme)}>
      {THEMES.map(({ value, label, icon: Icon }) => (
        <DropdownMenuRadioItem key={value} value={value}>
          <Icon size={14} strokeWidth={1.75} aria-hidden />
          {label}
        </DropdownMenuRadioItem>
      ))}
    </DropdownMenuRadioGroup>
  )
}

export function Wordmark() {
  const home = (event: MouseEvent) => {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) return
    event.preventDefault()
    navigate('/')
  }
  return (
    <a
      href="/"
      onClick={home}
      aria-label="Piper, new comparison"
      className="flex shrink-0 items-baseline rounded-sm px-1 text-lg font-bold tracking-[-0.02em]"
    >
      Piper
      <span aria-hidden className="ml-0.5 size-1.5 bg-brand" />
    </a>
  )
}

/** Bar of the screens without a workspace. */
export function Header({ onHelp }: { onHelp: () => void }) {
  const [palette, setPalette] = useState(false)
  const actions: Action[] = [
    ...themeActions(),
    {
      id: 'help',
      group: 'Help',
      label: 'Keyboard shortcuts',
      icon: CircleQuestionMark,
      keys: '?',
      run: onHelp,
    },
  ]
  return (
    <header className="flex h-12 shrink-0 items-center gap-1 px-3">
      <Wordmark />
      <span className="flex-1" />
      <IconButton icon={Command} label="Commands" hint={`${MOD}K`} onClick={() => setPalette(true)} />
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon" aria-label="Theme" title="Theme">
            <SunMoon size={15} strokeWidth={1.75} aria-hidden />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="min-w-36">
          <ThemeItems />
        </DropdownMenuContent>
      </DropdownMenu>
      <IconButton icon={CircleQuestionMark} label="Keyboard shortcuts" hint="?" onClick={onHelp} />
      <Palette actions={actions} open={palette} onOpen={setPalette} />
    </header>
  )
}
