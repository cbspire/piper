import { Check, CircleCheck, CircleDashed, CircleHelp, Copy, X, type LucideIcon } from 'lucide-react'
import {
  useEffect,
  useId,
  useRef,
  useState,
  type ComponentProps,
  type InputHTMLAttributes,
  type ReactNode,
  type SelectHTMLAttributes,
  type TextareaHTMLAttributes,
} from 'react'
import type { CauseStatus, Severity } from '../api/types'
import { announce } from '../lib/announce'
import { findColor, formatPercent, SEVERITY_LABEL } from '../lib/format'
import { copyText } from '../lib/hooks'

export const cx = (...names: (string | false | null | undefined)[]) => names.filter(Boolean).join(' ')

const BUTTON = {
  plain: 'border border-control bg-bg hover:bg-hover',
  primary: 'border border-accent bg-accent font-semibold text-on-accent hover:opacity-90',
  quiet: 'border border-transparent hover:bg-hover',
}

type ButtonProps = ComponentProps<'button'> & { kind?: keyof typeof BUTTON }

export function Button({ kind = 'plain', className, ...props }: ButtonProps) {
  return (
    <button
      type="button"
      {...props}
      className={cx(
        'inline-flex h-7 shrink-0 items-center justify-center gap-1.5 px-2.5 whitespace-nowrap disabled:opacity-50',
        BUTTON[kind],
        className,
      )}
    />
  )
}

type IconButtonProps = Omit<ButtonProps, 'children'> & { icon: LucideIcon; label: string; hint?: string }

export function IconButton({
  icon: Icon,
  label,
  hint,
  className,
  kind = 'quiet',
  ...props
}: IconButtonProps) {
  return (
    <Button
      kind={kind}
      aria-label={label}
      title={hint ? `${label} (${hint})` : label}
      {...props}
      className={cx('w-7 px-0!', className)}
    >
      <Icon size={15} strokeWidth={1.75} aria-hidden />
    </Button>
  )
}

const CONTROL =
  'w-full border border-control bg-bg px-2 aria-invalid:border-accent disabled:opacity-50 focus-visible:outline-offset-0'

export function Select({ className, ...props }: SelectHTMLAttributes<HTMLSelectElement>) {
  return <select {...props} className={cx(CONTROL, 'h-7 pr-1', className)} />
}

interface FieldProps {
  label: string
  hint?: string
  error?: string
  className?: string
}

export function TextField({
  label,
  hint,
  error,
  className,
  mono,
  ...props
}: FieldProps & { mono?: boolean; 'data-autofocus'?: boolean } & InputHTMLAttributes<HTMLInputElement>) {
  const id = useId()
  return (
    <div className={className}>
      <label htmlFor={id} className="mb-1 block font-medium">
        {label}
      </label>
      <input
        {...props}
        id={id}
        aria-invalid={error ? true : undefined}
        aria-describedby={error || hint ? `${id}-hint` : undefined}
        className={cx(CONTROL, 'h-8', mono && 'font-mono text-sm')}
      />
      <FieldHint id={`${id}-hint`} hint={hint} error={error} />
    </div>
  )
}

export function TextArea({
  label,
  hint,
  error,
  className,
  ...props
}: FieldProps & TextareaHTMLAttributes<HTMLTextAreaElement>) {
  const id = useId()
  return (
    <div className={className}>
      <label htmlFor={id} className="mb-1 block font-medium">
        {label}
      </label>
      <textarea
        rows={2}
        spellCheck={false}
        autoCapitalize="off"
        {...props}
        id={id}
        aria-invalid={error ? true : undefined}
        aria-describedby={error || hint ? `${id}-hint` : undefined}
        className={cx(CONTROL, 'block min-h-13 resize-y py-1.5 font-mono text-sm')}
      />
      <FieldHint id={`${id}-hint`} hint={hint} error={error} />
    </div>
  )
}

function FieldHint({ id, hint, error }: { id: string; hint?: string; error?: string }) {
  if (!hint && !error) return null
  return (
    <p id={id} className={cx('mt-1 text-sm', error ? 'text-accent' : 'text-muted')}>
      {error ?? hint}
    </p>
  )
}

export function Checkbox({
  label,
  detail,
  ...props
}: { label: string; detail?: string } & InputHTMLAttributes<HTMLInputElement>) {
  return (
    <label className="inline-flex min-h-7 items-center gap-2">
      <input type="checkbox" {...props} className="size-3.5" />
      <span>
        {label}
        {detail && <span className="ml-1.5 font-mono text-sm text-muted">{detail}</span>}
      </span>
    </label>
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
      label={label}
      onClick={() => void copy()}
      className={cx('h-6! w-6!', state === 'copied' && 'text-accent', className)}
    />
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
      className={cx('shrink-0', severity === 'high' ? 'text-accent' : 'text-text')}
    >
      {severity === 'info' ? (
        <path d="M3.5 3.5h3v3h-3z" fill="currentColor" />
      ) : (
        <>
          <path d="M.75.75h8.5v8.5H.75z" fill="none" stroke="currentColor" strokeWidth="1.5" />
          {severity === 'high' && <path d="M0 0h10v10H0z" fill="currentColor" />}
          {severity === 'medium' && <path d="M0 5h10v5H0z" fill="currentColor" />}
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

const CAUSE: Record<CauseStatus, { icon: LucideIcon; label: string; title: string }> = {
  confirmed: {
    icon: CircleCheck,
    label: 'Confirmed',
    title: 'The fix was applied in the browser and removed the difference.',
  },
  probable: {
    icon: CircleDashed,
    label: 'Probable',
    title: 'Styles and geometry agree. Not proved by applying the fix.',
  },
  unexplained: {
    icon: CircleHelp,
    label: 'Unexplained',
    title: 'Pixels differ and no CSS difference accounts for it.',
  },
}

export function CauseIcon({ status }: { status: CauseStatus }) {
  const { icon: Icon, label } = CAUSE[status]
  return (
    <Icon
      size={14}
      strokeWidth={1.75}
      role="img"
      aria-label={`Cause: ${label.toLowerCase()}`}
      className="shrink-0"
    />
  )
}

export function CauseTag({ status, confidence }: { status: CauseStatus; confidence: number }) {
  const { icon: Icon, label, title } = CAUSE[status]
  return (
    <span className="inline-flex items-center gap-1.5" title={title}>
      <Icon size={14} strokeWidth={1.75} aria-hidden />
      {label}
      {status !== 'unexplained' && <span className="text-muted">{formatPercent(confidence)}</span>}
    </span>
  )
}

/** A captured CSS value, always as text, with a swatch when it holds a colour. */
export function CssValue({ value }: { value: string }) {
  const color = findColor(value)
  return (
    <span className="font-mono text-sm break-words">
      {color && (
        <span
          aria-hidden
          className="mr-1.5 inline-block size-2.5 border border-control align-[-1px]"
          style={{ backgroundColor: color }}
        />
      )}
      {value || <span className="text-muted">none</span>}
    </span>
  )
}

export function Notice({ children, role }: { children: ReactNode; role?: 'alert' | 'status' }) {
  return (
    <div role={role} className="border border-control bg-surface px-3 py-2">
      {children}
    </div>
  )
}

export function Dialog({
  title,
  onClose,
  children,
}: {
  title: string
  onClose: () => void
  children: ReactNode
}) {
  const ref = useRef<HTMLDialogElement>(null)
  const id = useId()
  useEffect(() => {
    const dialog = ref.current
    if (dialog && !dialog.open) {
      dialog.showModal()
      dialog.querySelector<HTMLElement>('[data-autofocus]')?.focus()
    }
    return () => dialog?.close()
  }, [])
  return (
    <dialog
      ref={ref}
      className="dialog"
      aria-labelledby={id}
      onClose={onClose}
      onClick={(e) => e.target === e.currentTarget && e.currentTarget.close()}
    >
      <div className="p-4">
        <div className="mb-3 flex items-center justify-between">
          <h2 id={id} className="text-lg font-semibold">
            {title}
          </h2>
          <IconButton icon={X} label="Close" onClick={() => ref.current?.close()} />
        </div>
        {children}
      </div>
    </dialog>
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
      kind="quiet"
      disabled={busy}
      aria-label={armed ? `Confirm: ${label}` : label}
      onClick={() => void run()}
      onBlur={() => setArmed(false)}
      onKeyDown={(e) => {
        if (e.key === 'Escape' && armed) {
          e.preventDefault()
          setArmed(false)
        }
      }}
      className={cx('w-16 px-0! text-sm', armed ? 'border-accent! text-accent' : 'text-muted')}
    >
      {armed ? 'Confirm' : 'Delete'}
    </Button>
  )
}
