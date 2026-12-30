import type { MouseEvent } from 'react'
import { api } from '../api/client'
import type { ComparisonRecord } from '../api/types'
import { Button, cx, DeleteButton, Notice } from '../components/ui'
import { announce } from '../lib/announce'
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
    <span className="inline-flex items-center gap-1.5 whitespace-nowrap">
      <span
        aria-hidden
        className={cx(
          'size-1.5 border',
          status === 'done' && 'border-text bg-text',
          status === 'running' && 'running border-accent bg-accent',
          status === 'failed' && 'border-accent',
          (status === 'queued' || status === 'cancelled') && 'border-muted',
        )}
      />
      <span className={cx(status === 'failed' && 'text-accent', status === 'cancelled' && 'text-muted')}>
        {STATUS[status]}
      </span>
    </span>
  )
}

const TH = 'h-7 px-2 text-left font-medium text-muted first:pl-0'
const TD = 'px-2 py-1.5 align-baseline first:pl-0 max-md:block max-md:p-0'

interface Props {
  records?: ComparisonRecord[]
  error?: string
  onReload: () => void
  onRemoved: (id: string) => void
  onError: (message: string) => void
}

export function Recent({ records, error, onReload, onRemoved, onError }: Props) {
  return (
    <section aria-labelledby="recent" className="mt-8">
      <h2 id="recent" className="mb-1 text-lg font-semibold">
        Recent comparisons
      </h2>
      {error && (
        <Notice role="alert">
          <div className="flex flex-wrap items-center justify-between gap-2">
            {error}
            <Button onClick={onReload}>Retry</Button>
          </div>
        </Notice>
      )}
      {!records ? (
        !error && <p className="border-t py-2 text-muted">Loading…</p>
      ) : records.length === 0 ? (
        <p className="border-t py-2 text-muted">None yet.</p>
      ) : (
        <table role="table" className="w-full table-fixed border-b max-md:block">
          <thead role="rowgroup" className="max-md:sr-only">
            <tr role="row">
              <th scope="col" className={cx(TH, 'w-24')}>
                Status
              </th>
              <th scope="col" className={TH}>
                Reference and target
              </th>
              <th scope="col" className={cx(TH, 'w-32')}>
                Viewport
              </th>
              <th scope="col" className={cx(TH, 'w-22 text-right!')}>
                Similarity
              </th>
              <th scope="col" className={cx(TH, 'w-22 text-right!')}>
                Findings
              </th>
              <th scope="col" className={cx(TH, 'w-32 text-right!')}>
                Time
              </th>
              <th scope="col" className={cx(TH, 'w-20')}>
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
      className="border-t hover:bg-surface max-md:grid max-md:grid-cols-[1fr_auto] max-md:items-center max-md:gap-x-3 max-md:py-2"
    >
      <td role="cell" className={cx(TD, 'max-md:order-2')}>
        <StatusText record={r} />
      </td>
      <td role="cell" className={cx(TD, 'min-w-0 max-md:order-1 max-md:col-span-2')}>
        <a
          href={href}
          onClick={open}
          className="block font-mono text-sm hover:underline"
          title={`${r.reference}\n${r.target}`}
        >
          <span className="block truncate">{shortUrl(r.reference)}</span>
          <span className="block truncate text-muted">{shortUrl(r.target)}</span>
        </a>
      </td>
      <td role="cell" className={cx(TD, 'max-md:order-3 max-md:text-right')}>
        {viewportName(r.viewport)}
      </td>
      <td role="cell" className={cx(TD, 'text-right font-mono text-sm max-md:hidden')}>
        {r.summary ? formatSimilarity(r.summary.similarity) : ''}
      </td>
      <td role="cell" className={cx(TD, 'text-right font-mono text-sm max-md:order-4 max-md:text-left')}>
        {r.summary ? formatInt(r.summary.findings) : ''}
        {r.summary && <span className="md:hidden"> findings, {formatSimilarity(r.summary.similarity)}</span>}
      </td>
      <td role="cell" className={cx(TD, 'text-right whitespace-nowrap text-muted max-md:order-5')}>
        <time dateTime={r.createdAt} title={formatDateTime(r.createdAt)}>
          {formatTime(r.createdAt)}
        </time>
      </td>
      <td role="cell" className={cx(TD, 'py-0.5! text-right max-md:order-6 max-md:col-span-2')}>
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
