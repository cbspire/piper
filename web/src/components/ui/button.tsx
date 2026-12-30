import { cva, type VariantProps } from 'class-variance-authority'
import { Slot } from 'radix-ui'
import type { ComponentProps } from 'react'
import { cn } from '../../lib/cn'

const buttonVariants = cva(
  'inline-flex shrink-0 items-center justify-center gap-1.5 rounded-md font-medium whitespace-nowrap transition-colors duration-100 disabled:opacity-45 [&_svg]:shrink-0',
  {
    variants: {
      variant: {
        default: 'bg-primary text-on-primary hover:bg-primary-hover',
        secondary: 'bg-fill hover:bg-fill-hover',
        ghost: 'text-text hover:bg-fill aria-expanded:bg-fill',
      },
      size: {
        default: 'h-7 px-2.5',
        sm: 'h-6 rounded-sm px-2 text-sm',
        lg: 'h-9 px-3.5',
        icon: 'size-7',
        'icon-sm': 'size-6 rounded-sm',
      },
    },
    defaultVariants: { variant: 'secondary', size: 'default' },
  },
)

export type ButtonProps = ComponentProps<'button'> &
  VariantProps<typeof buttonVariants> & { asChild?: boolean }

export function Button({ className, variant, size, asChild, ...props }: ButtonProps) {
  const Comp = asChild ? Slot.Root : 'button'
  return (
    <Comp
      {...(asChild ? {} : { type: 'button' as const })}
      {...props}
      className={cn(buttonVariants({ variant, size }), className)}
    />
  )
}
