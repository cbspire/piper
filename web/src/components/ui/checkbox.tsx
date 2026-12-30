import { Check } from 'lucide-react'
import { Checkbox as Primitive } from 'radix-ui'
import { useId, type ReactNode } from 'react'
import { cn } from '../../lib/cn'

export function Checkbox({
  label,
  detail,
  checked,
  onChange,
  className,
}: {
  label: ReactNode
  detail?: string
  checked: boolean
  onChange: (checked: boolean) => void
  className?: string
}) {
  const id = useId()
  return (
    <span className={cn('inline-flex min-h-7 items-center gap-2', className)}>
      <Primitive.Root
        id={id}
        checked={checked}
        onCheckedChange={(value) => onChange(value === true)}
        className="flex size-4 shrink-0 items-center justify-center rounded-sm border border-field bg-raised data-[state=checked]:border-primary data-[state=checked]:bg-primary data-[state=checked]:text-on-primary"
      >
        <Primitive.Indicator>
          <Check size={12} strokeWidth={3} aria-hidden />
        </Primitive.Indicator>
      </Primitive.Root>
      <label htmlFor={id} className="select-none">
        {label}
        {detail && <span className="ml-1.5 text-muted">{detail}</span>}
      </label>
    </span>
  )
}
