import { Check } from 'lucide-react'
import { useEffect, useState } from 'react'
import { api } from '../api/client'
import type { ComparisonRecord } from '../api/types'
import { Button, cx, Notice } from '../components/ui'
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
    <dl className="mb-5 grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 text-sm">
      <dt className="text-muted">Reference</dt>
      <dd className="font-mono wrap-anywhere">{record.reference}</dd>
      <dt className="text-muted">Target</dt>
      <dd className="font-mono wrap-anywhere">{record.target}</dd>
      <dt className="text-muted">Viewport</dt>
      <dd className="font-mono">{viewportSize(record.viewport)}</dd>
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
    <main className="mx-auto w-full max-w-xl px-4 pt-[12vh]">
      <h1 className="mb-3 text-lg font-semibold">Comparing</h1>
      <Urls record={record} />
      <p aria-live="polite" className="sr-only">
        {label}
      </p>
      <ol className="border-t">
        {STAGES.map(([key, text], i) => (
          <li
            key={key}
            aria-current={i === current ? 'step' : undefined}
            className={cx('flex h-8 items-center gap-2.5 border-b', i !== current && 'text-muted')}
          >
            <span className="flex w-4 justify-center">
              {i < current ? (
                <Check size={14} role="img" aria-label="Done" />
              ) : (
                <span
                  aria-hidden
                  className={cx(
                    'size-1.5 border',
                    i === current ? 'running border-accent bg-accent' : 'border-muted',
                  )}
                />
              )}
            </span>
            {text}
            {i === current && (
              <span className="ml-auto font-mono text-sm text-muted">
                {elapsed < 60 ? `${elapsed} s` : formatDuration(elapsed * 1000)}
              </span>
            )}
          </li>
        ))}
        {current < 0 && <li className="flex h-8 items-center border-b">{label}</li>}
      </ol>
      {error && (
        <div className="mt-3">
          <Notice role="alert">{error}</Notice>
        </div>
      )}
      <Button onClick={() => void cancel()} disabled={busy} className="mt-4 h-8!">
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
    <main className="mx-auto w-full max-w-xl px-4 pt-[12vh]">
      <h1 className="mb-3 text-lg font-semibold">{failed ? 'Comparison failed' : 'Comparison cancelled'}</h1>
      <Urls record={record} />
      {failed && (
        <div role="alert" className="border border-accent bg-surface p-3">
          {record.stage && <p className="mb-1 text-sm text-muted">Stage: {stageLabel(record)}</p>}
          <p className="font-mono text-sm break-words whitespace-pre-wrap">
            {record.error || 'The server gave no reason.'}
          </p>
        </div>
      )}
      <div className="mt-4 flex gap-2">
        {onRerun && (
          <Button kind="primary" onClick={onRerun} className="h-8!">
            Run again
          </Button>
        )}
        <Button onClick={onEdit} className="h-8!">
          Edit and run again
        </Button>
      </div>
    </main>
  )
}
