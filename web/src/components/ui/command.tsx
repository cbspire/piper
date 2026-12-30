import { Command as Primitive } from 'cmdk'
import { Search } from 'lucide-react'
import type { ComponentProps } from 'react'
import { cn } from '../../lib/cn'

export const Command = Primitive

export function CommandInput(props: ComponentProps<typeof Primitive.Input>) {
  return (
    <div className="flex items-center gap-2.5 border-b border-line px-4">
      <Search size={15} aria-hidden className="shrink-0 text-muted" />
      <Primitive.Input {...props} className="h-12 w-full bg-transparent text-lg outline-none" />
    </div>
  )
}
export function CommandList({ className, ...props }: ComponentProps<typeof Primitive.List>) {
  return (
    <Primitive.List
      {...props}
      className={cn('max-h-80 overflow-y-auto overscroll-contain p-1.5', className)}
    />
  )
}
export function CommandEmpty(props: ComponentProps<typeof Primitive.Empty>) {
  return <Primitive.Empty {...props} className="px-2.5 py-6 text-center text-muted" />
}
export function CommandGroup(props: ComponentProps<typeof Primitive.Group>) {
  return (
    <Primitive.Group
      {...props}
      className="[&_[cmdk-group-heading]]:px-2.5 [&_[cmdk-group-heading]]:pt-2 [&_[cmdk-group-heading]]:pb-1 [&_[cmdk-group-heading]]:text-sm [&_[cmdk-group-heading]]:text-muted"
    />
  )
}
export function CommandItem(props: ComponentProps<typeof Primitive.Item>) {
  return (
    <Primitive.Item
      {...props}
      className="flex h-8 cursor-default items-center gap-2.5 rounded-md px-2.5 select-none data-[disabled=true]:opacity-50 data-[selected=true]:bg-fill [&_svg]:shrink-0 [&_svg]:text-muted"
    />
  )
}
