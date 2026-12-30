import { Check } from 'lucide-react'
import { useEffect, useState } from 'react'
import { api } from '../api/client'
import type { ComparisonRecord } from '../api/types'
import { Alert } from '../components/ui/alert'
import { Button } from '../components/ui/button'
import { cn } from '../lib/cn'
import { formatDuration, viewportSize } from '../lib/format'

const STAGES = [
  ['queued', 'Queued'],
  ['capturing', 'Capturing both pages'],
  ['comparing', 'Comparing pixels'],
  ['analyzing', 'Finding causes'],
  ['verifying', 'Verifying fixes'],
] as const

export const stageLabel = (record: ComparisonRecord) => {
  const stage = record.status === 'queued' ? 'queued' : record.stage
  return STAGES.find(([key]) => key === stage)?.[1] ?? (stage || 'Starting')
}

function Urls({ record }: { record: ComparisonRecord }) {
  return (
    <dl className="mb-8 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1">
      <dt className="text-muted">Reference</dt>
      <dd className="wrap-anywhere">{record.reference}</dd>
      <dt className="text-muted">Target</dt>
      <dd className="wrap-anywhere">{record.target}</dd>
      <dt className="text-muted">Viewport</dt>
      <dd>{viewportSize(record.viewport)}</dd>
    </dl>
  )
}

export function Progress({
  record,
  onChange,
}: {
  record: ComparisonRecord
  onChange: (record: ComparisonRecord) => void
}) {
  const [now, setNow] = useState(() => Date.now())
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 1000)
    return () => window.clearInterval(timer)
  }, [])

  const cancel = async () => {
    setBusy(true)
    try {
      onChange(await api.cancel(record.id))
    } catch (e) {
      setError((e as Error).message)
      setBusy(false)
    }
  }
  const label = stageLabel(record)
  const current = STAGES.findIndex(([, l]) => l === label)
  const elapsed = Math.floor(Math.max(0, now - Date.parse(record.createdAt)) / 1000)

  return (
    <main className="mx-auto w-full max-w-xl px-4 pt-[14vh]">
      <h1 className="mb-4 text-xl font-semibold">Comparing</h1>
      <Urls record={record} />
      <p aria-live="polite" className="sr-only">
        {label}
      </p>
      <ol className="space-y-1">
        {STAGES.map(([key, text], i) => (
          <li
            key={key}
            aria-current={i === current ? 'step' : undefined}
            className={cn(
              'flex h-9 items-center gap-3 rounded-md px-3',
              i === current ? 'bg-fill font-medium' : 'text-muted',
            )}
          >
            <span className="flex w-4 justify-center">
              {i < current ? (
                <Check size={14} role="img" aria-label="Done" />
              ) : (
                <span
                  aria-hidden
                  className={cn(i === current ? 'running size-2 bg-brand' : 'size-1.5 rounded-full bg-field')}
                />
              )}
            </span>
            {text}
            {i === current && (
              <span className="ml-auto font-normal text-muted">
                {elapsed < 60 ? `${elapsed} s` : formatDuration(elapsed * 1000)}
              </span>
            )}
          </li>
        ))}
        {current < 0 && <li className="flex h-9 items-center px-3">{label}</li>}
      </ol>
      {error && (
        <div className="mt-4">
          <Alert role="alert">{error}</Alert>
        </div>
      )}
      <Button onClick={() => void cancel()} disabled={busy} size="lg" className="mt-6">
        {busy ? 'Cancelling…' : 'Cancel'}
      </Button>
    </main>
  )
}

export function Stopped({
  record,
  onRerun,
  onEdit,
}: {
  record: ComparisonRecord
  onRerun?: () => void
  onEdit: () => void
}) {
  const failed = record.status === 'failed'
  return (
    <main className="mx-auto w-full max-w-xl px-4 pt-[14vh]">
      <h1 className="mb-4 text-xl font-semibold">{failed ? 'Comparison failed' : 'Comparison cancelled'}</h1>
      <Urls record={record} />
      {failed && (
        <Alert role="alert">
          {record.stage && <p className="mb-1 font-medium">Stopped at: {stageLabel(record)}</p>}
          <p className="font-mono text-sm whitespace-pre-wrap">
            {record.error || 'The server gave no reason.'}
          </p>
        </Alert>
      )}
      <div className="mt-6 flex gap-2">
        {onRerun && (
          <Button variant="default" size="lg" onClick={onRerun}>
            Run again
          </Button>
        )}
        <Button size="lg" onClick={onEdit}>
          Edit and run again
        </Button>
      </div>
    </main>
  )
}
