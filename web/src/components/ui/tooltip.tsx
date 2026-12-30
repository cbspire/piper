import { Tooltip as Primitive } from 'radix-ui'
import type { ComponentProps, ReactNode } from 'react'
import { cn } from '../../lib/cn'

export const TooltipProvider = Primitive.Provider

/** For sighted users only: the trigger must have its own accessible name. */
export function Tooltip({
  content,
  children,
  side,
}: {
  content: ReactNode
  children: ReactNode
  side?: ComponentProps<typeof Primitive.Content>['side']
}) {
  return (
    <Primitive.Root>
      <Primitive.Trigger asChild>{children}</Primitive.Trigger>
      <Primitive.Portal>
        <Primitive.Content
          side={side}
          sideOffset={6}
          collisionPadding={8}
          aria-hidden
          className={cn(
            'floating z-50 flex max-w-80 items-center gap-2 rounded-md bg-primary px-2 py-1 text-sm text-on-primary [&_kbd]:bg-on-primary/15 [&_kbd]:text-on-primary',
          )}
        >
          {content}
        </Primitive.Content>
      </Primitive.Portal>
    </Primitive.Root>
  )
}
