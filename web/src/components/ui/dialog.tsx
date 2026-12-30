import { X } from 'lucide-react'
import { Dialog as Primitive } from 'radix-ui'
import type { ReactNode } from 'react'
import { cn } from '../../lib/cn'
import { Button } from './button'

/**
 * The backdrop is a plain element: Dialog.Overlay locks the scroll with an
 * injected <style>, which the security policy blocks. styles.css does it.
 */
export function Dialog({
  title,
  hideTitle,
  onClose,
  className,
  children,
}: {
  title: string
  hideTitle?: boolean
  onClose: () => void
  className?: string
  children: ReactNode
}) {
  return (
    <Primitive.Root open onOpenChange={(open) => !open && onClose()}>
      <Primitive.Portal>
        <div aria-hidden data-modal className="fixed inset-0 z-40 bg-scrim" />
        <Primitive.Content
          aria-describedby={undefined}
          className={cn(
            'floating fixed top-[14vh] left-1/2 z-50 max-h-[76vh] w-[min(30rem,calc(100vw-2rem))] -translate-x-1/2 overflow-y-auto overscroll-contain rounded-xl bg-raised text-text shadow-float outline-none',
            !hideTitle && 'p-5',
            className,
          )}
        >
          <Primitive.Title className={hideTitle ? 'sr-only' : 'mb-4 pr-8 text-lg font-semibold'}>
            {title}
          </Primitive.Title>
          {children}
          {!hideTitle && (
            <Primitive.Close asChild>
              <Button variant="ghost" size="icon" aria-label="Close" className="absolute top-4 right-4">
                <X size={15} aria-hidden />
              </Button>
            </Primitive.Close>
          )}
        </Primitive.Content>
      </Primitive.Portal>
    </Primitive.Root>
  )
}
