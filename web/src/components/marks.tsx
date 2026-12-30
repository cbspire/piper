import { Check, CircleCheck, CircleDashed, CircleHelp, Copy, Trash2, X, type LucideIcon } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import type { CauseStatus, Severity } from '../api/types'
import { announce } from '../lib/announce'
import { cn } from '../lib/cn'
import { findColor, formatPercent, SEVERITY_LABEL } from '../lib/format'
import { copyText } from '../lib/hooks'
import { Button, type ButtonProps } from './ui/button'
import { Kbd } from './ui/kbd'
import { Tooltip } from './ui/tooltip'

export function IconButton({
  icon: Icon,
  label,
  hint,
  size = 'icon',
  variant = 'ghost',
  ...props
}: Omit<ButtonProps, 'children'> & { icon: LucideIcon; label: string; hint?: string }) {
  return (
    <Tooltip
      content={
        <>
          {label}
          {hint && <Kbd>{hint}</Kbd>}
        </>
      }
    >
      <Button variant={variant} size={size} aria-label={label} {...props}>
        <Icon size={size === 'icon-sm' ? 13 : 15} strokeWidth={1.75} aria-hidden />
      </Button>
    </Tooltip>
  )
}

export function CopyButton({ text, label, className }: { text: string; label: string; className?: string }) {
  const [state, setState] = useState<'idle' | 'copied' | 'failed'>('idle')
  const timer = useRef(0)
  useEffect(() => () => window.clearTimeout(timer.current), [])
  const copy = async () => {
    const ok = await copyText(text)
    setState(ok ? 'copied' : 'failed')
    announce(ok ? 'Copied.' : 'Copy failed. Select the text and copy it.')
    window.clearTimeout(timer.current)
    timer.current = window.setTimeout(() => setState('idle'), 1500)
  }
  return (
    <IconButton
      icon={state === 'copied' ? Check : state === 'failed' ? X : Copy}
      size="icon-sm"
      label={label}
      onClick={() => void copy()}
      className={cn('text-muted hover:text-text', state === 'copied' && 'text-good', className)}
    />
  )
}

/** Deletes on the second click, in the same place and without a dialog. */
export function DeleteButton({ label, onDelete }: { label: string; onDelete: () => Promise<void> }) {
  const [armed, setArmed] = useState(false)
  const [busy, setBusy] = useState(false)
  const run = async () => {
    if (!armed) return setArmed(true)
    setBusy(true)
    try {
      await onDelete()
    } finally {
      setBusy(false)
      setArmed(false)
    }
  }
  return (
    <Button
      variant="ghost"
      size="sm"
      disabled={busy}
      aria-label={armed ? `Confirm: ${label}` : label}
      title={armed ? undefined : 'Delete'}
      onClick={() => void run()}
      onBlur={() => setArmed(false)}
      onKeyDown={(e) => {
        if (e.key === 'Escape' && armed) {
          e.preventDefault()
          setArmed(false)
        }
      }}
      className={cn(
        'w-16 px-0',
        armed ? 'bg-warn-fill text-warn hover:bg-warn-fill' : 'text-muted hover:text-text',
      )}
    >
      {armed ? 'Delete?' : <Trash2 size={14} strokeWidth={1.75} aria-hidden />}
    </Button>
  )
}

/** Filled, half, empty, dot: readable without colour. */
export function SeverityIcon({ severity }: { severity: Severity }) {
  return (
    <svg
      viewBox="0 0 10 10"
      width="10"
      height="10"
      aria-hidden
      className={cn('shrink-0', severity === 'high' ? 'text-high' : 'text-muted')}
    >
      {severity === 'info' ? (
        <rect x="3.25" y="3.25" width="3.5" height="3.5" rx="1" fill="currentColor" />
      ) : (
        <>
          <rect
            x=".7"
            y=".7"
            width="8.6"
            height="8.6"
            rx="2"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.4"
          />
          {severity === 'high' && <rect width="10" height="10" rx="2.6" fill="currentColor" />}
          {severity === 'medium' && (
            <path d="M0 5h10v2.4A2.6 2.6 0 0 1 7.4 10H2.6A2.6 2.6 0 0 1 0 7.4z" fill="currentColor" />
          )}
        </>
      )}
    </svg>
  )
}

export function SeverityTag({ severity }: { severity: Severity }) {
  return (
    <span className="inline-flex items-center gap-1.5">
      <SeverityIcon severity={severity} />
      {SEVERITY_LABEL[severity]}
    </span>
  )
}

const CAUSE: Record<CauseStatus, { icon: LucideIcon; label: string; title: string; className: string }> = {
  confirmed: {
    icon: CircleCheck,
    label: 'Confirmed',
    title: 'The fix was applied in the browser and removed the difference.',
    className: 'text-good',
  },
  probable: {
    icon: CircleDashed,
    label: 'Probable',
    title: 'Styles and geometry agree. Not proved by applying the fix.',
    className: 'text-muted',
  },
  unexplained: {
    icon: CircleHelp,
    label: 'Unexplained',
    title: 'Pixels differ and no CSS difference accounts for it.',
    className: 'text-muted',
  },
}

export function CauseIcon({ status }: { status: CauseStatus }) {
  const { icon: Icon, label, className } = CAUSE[status]
  return (
    <Icon
      size={14}
      strokeWidth={1.75}
      role="img"
      aria-label={`Cause: ${label.toLowerCase()}`}
      className={cn('shrink-0', className)}
    />
  )
}

export function CauseTag({ status, confidence }: { status: CauseStatus; confidence: number }) {
  const { icon: Icon, label, title, className } = CAUSE[status]
  return (
    <span className="inline-flex items-center gap-1.5" title={title}>
      <Icon size={14} strokeWidth={1.75} aria-hidden className={className} />
      {label}
      {status !== 'unexplained' && <span className="text-muted">{formatPercent(confidence)}</span>}
    </span>
  )
}

/** A captured CSS value, always as text, with a swatch when it holds a colour. */
export function CssValue({ value }: { value: string }) {
  const color = findColor(value)
  return (
    <span className="font-mono text-sm wrap-anywhere">
      {color && (
        <span
          aria-hidden
          className="mr-1.5 inline-block size-2.5 rounded-[3px] border border-field align-[-1px]"
          style={{ backgroundColor: color }}
        />
      )}
      {value || <span className="text-muted">none</span>}
    </span>
  )
}

export const TextLink = ({ children, ...props }: { children: ReactNode; onClick: () => void }) => (
  <button
    type="button"
    {...props}
    className="rounded-sm text-text underline decoration-field underline-offset-2 hover:decoration-text"
  >
    {children}
  </button>
)
