import { Check, ChevronRight } from 'lucide-react'
import { DropdownMenu as Primitive } from 'radix-ui'
import type { ComponentProps, ReactNode } from 'react'
import { cn } from '../../lib/cn'

/** Not modal: the scroll lock of the modal one injects a <style>, which the security policy blocks. */
export const DropdownMenu = (props: ComponentProps<typeof Primitive.Root>) => (
  <Primitive.Root modal={false} {...props} />
)
export const DropdownMenuTrigger = Primitive.Trigger
export const DropdownMenuGroup = Primitive.Group
export const DropdownMenuSub = Primitive.Sub
export const DropdownMenuRadioGroup = Primitive.RadioGroup

const SURFACE =
  'floating z-50 min-w-48 overflow-y-auto rounded-lg bg-raised p-1 text-text shadow-float outline-none'
const ITEM =
  'relative flex h-7 cursor-default items-center gap-2 rounded-md px-2 outline-none select-none data-disabled:text-muted data-disabled:opacity-60 data-highlighted:bg-fill data-[state=open]:bg-fill [&_svg]:shrink-0 [&_svg]:text-muted'

export function DropdownMenuContent({ className, ...props }: ComponentProps<typeof Primitive.Content>) {
  return (
    <Primitive.Portal>
      <Primitive.Content
        sideOffset={6}
        collisionPadding={8}
        {...props}
        className={cn(SURFACE, 'max-h-(--radix-dropdown-menu-content-available-height)', className)}
      />
    </Primitive.Portal>
  )
}
export function DropdownMenuItem({ className, ...props }: ComponentProps<typeof Primitive.Item>) {
  return <Primitive.Item {...props} className={cn(ITEM, className)} />
}
export function DropdownMenuRadioItem({
  className,
  children,
  ...props
}: ComponentProps<typeof Primitive.RadioItem>) {
  return (
    <Primitive.RadioItem {...props} className={cn(ITEM, 'pr-8', className)}>
      {children}
      <Primitive.ItemIndicator className="absolute right-2">
        <Check size={14} aria-hidden className="text-text!" />
      </Primitive.ItemIndicator>
    </Primitive.RadioItem>
  )
}
export function DropdownMenuSubTrigger({
  className,
  children,
  ...props
}: ComponentProps<typeof Primitive.SubTrigger>) {
  return (
    <Primitive.SubTrigger {...props} className={cn(ITEM, className)}>
      {children}
      <ChevronRight size={14} aria-hidden className="ml-auto" />
    </Primitive.SubTrigger>
  )
}
export function DropdownMenuSubContent({ className, ...props }: ComponentProps<typeof Primitive.SubContent>) {
  return (
    <Primitive.Portal>
      <Primitive.SubContent
        sideOffset={4}
        collisionPadding={8}
        {...props}
        className={cn(SURFACE, className)}
      />
    </Primitive.Portal>
  )
}
export function DropdownMenuSeparator() {
  return <Primitive.Separator className="mx-2 my-1 h-px bg-line" />
}
export function DropdownMenuLabel({ children }: { children: ReactNode }) {
  return <Primitive.Label className="px-2 pt-1.5 pb-1 text-sm text-muted">{children}</Primitive.Label>
}
export function DropdownMenuShortcut({ children }: { children: ReactNode }) {
  return <span className="ml-auto pl-4 text-sm text-muted">{children}</span>
}
