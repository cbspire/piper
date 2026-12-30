import { cn } from '../../lib/cn'

/** One choice out of a few, as pressed buttons, so that every one can be reached with Tab. */
export function Segmented<T extends string>({
  label,
  options,
  value,
  onChange,
  className,
}: {
  label: string
  options: { value: T; label: string; title?: string }[]
  value: T
  onChange: (value: T) => void
  className?: string
}) {
  return (
    <div role="group" aria-label={label} className={cn('flex rounded-md bg-fill p-0.5', className)}>
      {options.map((o) => (
        <button
          key={o.value}
          type="button"
          aria-pressed={o.value === value}
          title={o.title}
          onClick={() => onChange(o.value)}
          className="h-6 flex-1 rounded-sm px-2.5 font-medium whitespace-nowrap text-muted transition-colors duration-100 hover:text-text aria-pressed:bg-raised aria-pressed:text-text aria-pressed:shadow-key"
        >
          {o.label}
        </button>
      ))}
    </div>
  )
}
