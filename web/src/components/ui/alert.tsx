import { CircleAlert, X } from 'lucide-react'
import type { ReactNode } from 'react'
import { Button } from './button'

export function Alert({
  children,
  role,
  action,
  onDismiss,
}: {
  children: ReactNode
  role?: 'alert' | 'status'
  action?: ReactNode
  onDismiss?: () => void
}) {
  return (
    <div role={role} className="flex items-start gap-2.5 rounded-lg bg-warn-fill px-3 py-2">
      <CircleAlert size={15} aria-hidden className="mt-0.5 shrink-0 text-warn" />
      <div className="min-w-0 flex-1 wrap-anywhere">{children}</div>
      {action}
      {onDismiss && (
        <Button variant="ghost" size="icon-sm" aria-label="Dismiss" onClick={onDismiss} className="-my-0.5">
          <X size={14} aria-hidden />
        </Button>
      )}
    </div>
  )
}
