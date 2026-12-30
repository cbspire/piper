import type { MouseEvent } from 'react'
import { api } from '../api/client'
import type { ComparisonRecord } from '../api/types'
import { DeleteButton } from '../components/marks'
import { Alert } from '../components/ui/alert'
import { Button } from '../components/ui/button'
import { announce } from '../lib/announce'
import { cn } from '../lib/cn'
import {
  formatDateTime,
  formatInt,
  formatSimilarity,
  formatTime,
  shortUrl,
  viewportName,
} from '../lib/format'
import { navigate } from '../lib/router'

const STATUS: Record<ComparisonRecord['status'], string> = {
  queued: 'Queued',
  running: 'Running',
  done: 'Done',
  failed: 'Failed',
  cancelled: 'Cancelled',
}

export function StatusText({ record }: { record: ComparisonRecord }) {
  const { status } = record
  return (
    <span className="inline-flex items-center gap-2 whitespace-nowrap">
      <span
        aria-hidden
        className={cn(
          'size-1.5 rounded-full',
          status === 'done' && 'bg-good',
          status === 'running' && 'running rounded-none bg-brand',
          status === 'failed' && 'bg-warn',
          (status === 'queued' || status === 'cancelled') && 'bg-field',
        )}
      />
      <span className={cn(status === 'failed' && 'text-warn', status === 'cancelled' && 'text-muted')}>
        {STATUS[status]}
      </span>
    </span>
  )
}

const TH = 'h-8 px-2 text-left font-normal text-muted first:pl-3'
const TD = 'px-2 py-2.5 align-middle first:rounded-l-lg first:pl-3 last:rounded-r-lg max-md:block max-md:p-0!'

interface Props {
  records?: ComparisonRecord[]
  error?: string
  onReload: () => void
  onRemoved: (id: string) => void
  onError: (message: string) => void
}

export function Recent({ records, error, onReload, onRemoved, onError }: Props) {
  return (
    <section aria-labelledby="recent" className="mt-12">
      <h2 id="recent" className="mb-2 text-lg font-semibold">
        Recent comparisons
      </h2>
      {error && (
        <Alert role="alert" action={<Button onClick={onReload}>Retry</Button>}>
          {error}
        </Alert>
      )}
      {!records ? (
        !error && <p className="py-2 text-muted">Loading…</p>
      ) : records.length === 0 ? (
        <p className="py-2 text-muted">None yet.</p>
      ) : (
        <table
          role="table"
          className="-mx-3 w-[calc(100%+1.5rem)] table-fixed max-md:mx-0 max-md:block max-md:w-full"
        >
          <thead role="rowgroup" className="max-md:sr-only">
            <tr role="row">
              <th scope="col" className={cn(TH, 'w-28')}>
                Status
              </th>
              <th scope="col" className={TH}>
                Reference and target
              </th>
              <th scope="col" className={cn(TH, 'w-32')}>
                Viewport
              </th>
              <th scope="col" className={cn(TH, 'w-22 text-right!')}>
                Similarity
              </th>
              <th scope="col" className={cn(TH, 'w-22 text-right!')}>
                Findings
              </th>
              <th scope="col" className={cn(TH, 'w-32 text-right!')}>
                Time
              </th>
              <th scope="col" className={cn(TH, 'w-20')}>
                <span className="sr-only">Actions</span>
              </th>
            </tr>
          </thead>
          <tbody role="rowgroup" className="max-md:block">
            {records.map((r) => (
              <Row key={r.id} record={r} onRemoved={onRemoved} onError={onError} />
            ))}
          </tbody>
        </table>
      )}
    </section>
  )
}

function Row({
  record: r,
  onRemoved,
  onError,
}: { record: ComparisonRecord } & Pick<Props, 'onRemoved' | 'onError'>) {
  const href = `/c/${encodeURIComponent(r.id)}`
  const open = (event: MouseEvent) => {
    if (event.metaKey || event.ctrlKey || event.shiftKey || event.button !== 0) return
    event.preventDefault()
    navigate(href)
  }
  return (
    <tr
      role="row"
      className="hover:bg-fill max-md:grid max-md:grid-cols-[1fr_auto] max-md:items-center max-md:gap-x-3 max-md:gap-y-0.5 max-md:border-t max-md:border-line max-md:py-3"
    >
      <td role="cell" className={cn(TD, 'max-md:order-3')}>
        <StatusText record={r} />
      </td>
      <td role="cell" className={cn(TD, 'min-w-0 max-md:order-1')}>
        <a
          href={href}
          onClick={open}
          className="block rounded-sm hover:underline"
          title={`${r.reference}\n${r.target}`}
        >
          <span className="block truncate">{shortUrl(r.reference)}</span>
          <span className="block truncate text-muted">{shortUrl(r.target)}</span>
        </a>
      </td>
      <td role="cell" className={cn(TD, 'max-md:order-4 max-md:text-right')}>
        {viewportName(r.viewport)}
      </td>
      <td role="cell" className={cn(TD, 'text-right max-md:hidden')}>
        {r.summary ? formatSimilarity(r.summary.similarity) : ''}
      </td>
      <td role="cell" className={cn(TD, 'text-right max-md:order-5 max-md:text-left')}>
        {r.summary ? formatInt(r.summary.findings) : ''}
        {r.summary && <span className="md:hidden"> findings, {formatSimilarity(r.summary.similarity)}</span>}
      </td>
      <td role="cell" className={cn(TD, 'text-right whitespace-nowrap text-muted max-md:order-6')}>
        <time dateTime={r.createdAt} title={formatDateTime(r.createdAt)}>
          {formatTime(r.createdAt)}
        </time>
      </td>
      <td role="cell" className={cn(TD, 'py-0 text-right max-md:order-2 max-md:-mr-4')}>
        <DeleteButton
          label={`Delete the comparison of ${shortUrl(r.reference)} and ${shortUrl(r.target)}`}
          onDelete={async () => {
            try {
              await api.remove(r.id)
              onRemoved(r.id)
              announce('Comparison deleted.')
            } catch (e) {
              onError((e as Error).message)
            }
          }}
        />
      </td>
    </tr>
  )
}
