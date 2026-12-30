import { ChevronDown } from 'lucide-react'
import { useId, type ComponentProps, type ReactNode } from 'react'
import { cn } from '../../lib/cn'

export const CONTROL =
  'w-full rounded-md border border-field bg-raised px-2.5 aria-invalid:border-warn aria-invalid:ring-1 aria-invalid:ring-warn disabled:opacity-45 focus-visible:outline-offset-0'

export const Input = ({ className, ...props }: ComponentProps<'input'>) => (
  <input {...props} className={cn(CONTROL, 'h-8', className)} />
)

/** The native control: the platform's own list, and no injected style. */
export function NativeSelect({ className, children, ...props }: ComponentProps<'select'>) {
  return (
    <span className={cn('relative inline-flex w-full', className)}>
      <select {...props} className={cn(CONTROL, 'h-8 appearance-none truncate pr-7')}>
        {children}
      </select>
      <ChevronDown
        size={14}
        aria-hidden
        className="pointer-events-none absolute top-1/2 right-2 -translate-y-1/2 text-muted"
      />
    </span>
  )
}

interface FieldProps {
  label: string
  hint?: string
  error?: string
  className?: string
}

export function Field({
  label,
  hint,
  error,
  className,
  children,
}: FieldProps & { children: (props: ControlProps) => ReactNode }) {
  const id = useId()
  return (
    <div className={className}>
      <label htmlFor={id} className="mb-1.5 block font-medium">
        {label}
      </label>
      {children({
        id,
        'aria-invalid': error ? true : undefined,
        'aria-describedby': error || hint ? `${id}-hint` : undefined,
      })}
      {(error ?? hint) && (
        <p id={`${id}-hint`} className={cn('mt-1.5 text-sm', error ? 'text-warn' : 'text-muted')}>
          {error ?? hint}
        </p>
      )}
    </div>
  )
}
interface ControlProps {
  id: string
  'aria-invalid'?: true
  'aria-describedby'?: string
}

export function TextField({
  label,
  hint,
  error,
  className,
  mono,
  large,
  ...props
}: FieldProps & { mono?: boolean; large?: boolean } & ComponentProps<'input'>) {
  return (
    <Field label={label} hint={hint} error={error} className={className}>
      {(control) => (
        <Input
          {...props}
          {...control}
          className={cn(mono && 'font-mono text-sm', large && 'h-10 px-3 text-base')}
        />
      )}
    </Field>
  )
}

export function TextArea({
  label,
  hint,
  error,
  className,
  ...props
}: FieldProps & ComponentProps<'textarea'>) {
  return (
    <Field label={label} hint={hint} error={error} className={className}>
      {(control) => (
        <textarea
          rows={2}
          spellCheck={false}
          autoCapitalize="off"
          {...props}
          {...control}
          className={cn(CONTROL, 'block min-h-14 resize-y py-1.5 font-mono text-sm')}
        />
      )}
    </Field>
  )
}
