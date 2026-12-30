import { Search, TriangleAlert } from 'lucide-react'
import { memo, useEffect, useRef, useState, type KeyboardEvent, type ReactNode, type Ref } from 'react'
import type { Category, Finding, Report, Severity } from '../api/types'
import { CauseIcon, cx, Select, SeverityIcon } from '../components/ui'
import { CATEGORIES, countFilters, SEVERITIES, type Filters } from '../lib/filters'
import {
  CATEGORY_LABEL,
  formatDateTime,
  formatDuration,
  formatInt,
  formatSimilarity,
  plural,
  px,
  SEVERITY_LABEL,
  viewportSize,
} from '../lib/format'
import type { Selection } from './geometry'

type Tab = 'findings' | 'unmatched' | 'code' | 'raw' | 'capture'

interface Props {
  report: Report
  visible: Finding[]
  filters: Filters
  onFilters: (filters: Filters) => void
  selection: Selection | null
  onSelect: (selection: Selection) => void
  /** The finding pointed at, null for none. */
  onPreview: (id: string | null) => void
  searchRef: Ref<HTMLInputElement>
}

export const isClean = (report: Report) => report.regions.length === 0 && report.findings.length === 0

export function Sidebar(props: Props) {
  const { report } = props
  const [tab, setTab] = useState<Tab>('findings')
  const tabs: { value: Tab; label: string; count?: number; title?: string }[] = [
    { value: 'findings', label: 'Differences', count: report.findings.length },
    { value: 'unmatched', label: 'Unmatched', count: report.unmatched.length },
    { value: 'code', label: 'Code', title: 'Differences in code only', count: report.implementation.length },
    {
      value: 'raw',
      label: 'Raw',
      title: 'All pixel regions and suppressed differences',
      count: report.regions.length + (report.suppressedTotal ?? report.suppressed?.length ?? 0),
    },
    { value: 'capture', label: 'Capture' },
  ]
  if (isClean(report)) return <Clean report={report} />

  const keys = (event: KeyboardEvent) => {
    const step = { ArrowRight: 1, ArrowLeft: -1 }[event.key]
    if (!step) return
    event.preventDefault()
    const next = tabs[(tabs.findIndex((t) => t.value === tab) + step + tabs.length) % tabs.length]
    if (!next) return
    setTab(next.value)
    document.getElementById(`tab-${next.value}`)?.focus()
  }
  return (
    <div className="flex h-full min-h-0 flex-col">
      <div
        role="tablist"
        aria-label="Report"
        onKeyDown={keys}
        className="flex h-10 shrink-0 overflow-x-auto overflow-y-hidden border-b px-0.5"
      >
        {tabs.map((t) => (
          <button
            key={t.value}
            id={`tab-${t.value}`}
            type="button"
            role="tab"
            title={t.title}
            aria-selected={tab === t.value}
            aria-controls="report-panel"
            tabIndex={tab === t.value ? 0 : -1}
            onClick={() => setTab(t.value)}
            className={cx(
              'relative flex flex-col items-start justify-center px-1.5 text-sm/4 whitespace-nowrap focus-visible:-outline-offset-2',
              tab === t.value
                ? 'font-medium after:absolute after:inset-x-1.5 after:bottom-0 after:h-0.5 after:bg-accent'
                : 'text-muted hover:text-text',
            )}
          >
            <span>
              {t.label}
              {t.value === 'capture' && report.warnings.length > 0 && (
                <TriangleAlert
                  size={12}
                  role="img"
                  aria-label="has warnings"
                  className="ml-1 inline align-[-1px] text-text"
                />
              )}
            </span>{' '}
            {t.count !== undefined && <span className="font-mono text-xs text-muted">{t.count}</span>}
          </button>
        ))}
      </div>
      <div
        id="report-panel"
        role="tabpanel"
        aria-labelledby={`tab-${tab}`}
        className="flex min-h-0 flex-1 flex-col"
      >
        {tab === 'findings' && <Findings {...props} />}
        {tab === 'unmatched' && <Unmatched {...props} />}
        {tab === 'code' && <CodeOnly {...props} />}
        {tab === 'raw' && <Raw {...props} />}
        {tab === 'capture' && (
          <div className="min-h-0 flex-1 overflow-auto">
            <Capture report={report} />
          </div>
        )}
      </div>
    </div>
  )
}

function Clean({ report }: { report: Report }) {
  return (
    <div className="h-full overflow-auto">
      <div className="border-b p-3">
        <h2 className="text-lg font-semibold">No visual differences</h2>
        <p className="mt-1 text-muted">
          {formatInt(report.summary.comparedPixels)} pixels compared, color threshold{' '}
          {report.options.threshold}.
          {report.summary.ignoredPixels > 0 && ` ${formatInt(report.summary.ignoredPixels)} ignored.`}
        </p>
      </div>
      <Capture report={report} />
    </div>
  )
}

function Findings({ report, visible, filters, onFilters, selection, onSelect, onPreview, searchRef }: Props) {
  const counts = countFilters(report.findings, filters)
  const selectedId = selection?.kind === 'finding' ? selection.id : null
  const toggle = (severity: Severity) =>
    onFilters({
      ...filters,
      severities: filters.severities.includes(severity)
        ? filters.severities.filter((s) => s !== severity)
        : [...filters.severities, severity],
    })
  return (
    <>
      <div className="shrink-0 space-y-2 border-b p-2">
        <div className="flex gap-2">
          <div className="relative min-w-0 flex-1">
            <Search size={13} aria-hidden className="absolute top-2 left-2 text-muted" />
            <input
              ref={searchRef}
              type="search"
              aria-label="Search differences"
              placeholder="Search"
              value={filters.query}
              onChange={(e) => onFilters({ ...filters, query: e.target.value })}
              onKeyDown={(e) => {
                if (e.key !== 'Escape') return
                e.preventDefault()
                if (filters.query) onFilters({ ...filters, query: '' })
                else e.currentTarget.blur()
              }}
              className="h-7 w-full border border-control bg-bg pr-1 pl-7"
            />
          </div>
          <Select
            aria-label="Category"
            value={filters.category}
            onChange={(e) => onFilters({ ...filters, category: e.target.value as Category | '' })}
            className="w-32!"
          >
            <option value="">All types ({counts.allCategories})</option>
            {CATEGORIES.filter((c) => counts.categories[c] > 0 || c === filters.category).map((c) => (
              <option key={c} value={c}>
                {CATEGORY_LABEL[c]} ({counts.categories[c]})
              </option>
            ))}
          </Select>
        </div>
        <div role="group" aria-label="Severity" className="grid grid-cols-4">
          {SEVERITIES.map((s) => {
            const pressed = filters.severities.includes(s)
            return (
              <button
                key={s}
                type="button"
                aria-pressed={pressed}
                aria-label={`${SEVERITY_LABEL[s]}, ${counts.severities[s]}`}
                onClick={() => toggle(s)}
                className={cx(
                  'relative -ml-px flex h-6 items-center justify-center gap-1 border border-control text-xs first:ml-0 focus-visible:z-10',
                  pressed ? 'bg-hover font-semibold' : 'hover:bg-hover',
                  !counts.severities[s] && !pressed && 'text-muted',
                )}
              >
                <SeverityIcon severity={s} />
                {s === 'medium' ? 'Med' : SEVERITY_LABEL[s]}
                <span className="font-mono">{counts.severities[s]}</span>
              </button>
            )
          })}
        </div>
      </div>
      {report.combinedFix && (
        <button
          type="button"
          aria-current={selection?.kind === 'combined' || undefined}
          onClick={() => onSelect({ kind: 'combined' })}
          className={cx(
            'flex shrink-0 items-baseline justify-between gap-2 border-b px-2 py-1.5 text-left focus-visible:-outline-offset-2',
            selection?.kind === 'combined' ? 'bg-text text-bg' : 'hover:bg-hover',
          )}
        >
          <span>Combined fix, {plural(report.combinedFix.findings.length, 'finding')}</span>
          <span className="font-mono text-sm">
            {formatInt(report.combinedFix.beforePixels)} → {formatInt(report.combinedFix.afterPixels)} px
          </span>
        </button>
      )}
      {visible.length ? (
        <ol aria-label="Differences" className="min-h-0 flex-1 overflow-auto">
          {visible.map((f) => (
            <FindingRow
              key={f.id}
              finding={f}
              selected={f.id === selectedId}
              onSelect={onSelect}
              onPreview={onPreview}
            />
          ))}
        </ol>
      ) : (
        <div className="p-3">
          {report.findings.length ? (
            <>
              <p className="mb-2">No difference matches the filters.</p>
              <button
                type="button"
                className="underline"
                onClick={() => onFilters({ query: '', severities: [], category: '' })}
              >
                Clear filters
              </button>
            </>
          ) : (
            <p>
              {plural(report.regions.length, 'region')} with changed pixels, below the size of a finding. See
              the Difference view.
            </p>
          )}
        </div>
      )}
    </>
  )
}

const ROW = 'flex w-full gap-2 border-b px-2 py-1.5 text-left focus-visible:-outline-offset-2'

function useVisible(selected: boolean) {
  const ref = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (selected) ref.current?.scrollIntoView({ block: 'nearest' })
  }, [selected])
  return ref
}

const FindingRow = memo(function FindingRow({
  finding: f,
  selected,
  onSelect,
  onPreview,
}: {
  finding: Finding
  selected: boolean
  onPreview: (id: string | null) => void
  onSelect: (selection: Selection) => void
}) {
  const ref = useVisible(selected)
  const count = 1 + (f.occurrences?.length ?? 0)
  return (
    <li>
      <button
        ref={ref}
        type="button"
        aria-current={selected || undefined}
        onClick={() => onSelect({ kind: 'finding', id: f.id })}
        onPointerEnter={() => onPreview(f.id)}
        onPointerLeave={() => onPreview(null)}
        onFocus={(e) => e.currentTarget.matches(':focus-visible') && onPreview(f.id)}
        onBlur={() => onPreview(null)}
        className={cx(
          ROW,
          selected ? 'bg-text text-bg [&_.text-muted]:text-bg [&_svg]:text-bg' : 'hover:bg-hover',
        )}
      >
        <span className="w-5 shrink-0 pt-px text-right font-mono text-sm text-muted">
          {f.id.replace(/^f/, '')}
        </span>
        <span className="flex shrink-0 pt-[5px]">
          <SeverityIcon severity={f.severity} />
          <span className="sr-only">{SEVERITY_LABEL[f.severity]}.</span>
        </span>
        <span className="min-w-0 flex-1">
          <span className="line-clamp-2 break-words">{f.title}</span>
          <span className="flex gap-1.5 text-sm text-muted">
            <span>{CATEGORY_LABEL[f.category]}</span>
            {count > 1 && <span>×{count}</span>}
            <span className="truncate font-mono text-xs leading-4.5">
              {f.target?.selector ?? f.reference?.selector}
            </span>
          </span>
        </span>
        <span className="flex pt-[3px]">
          <CauseIcon status={f.cause.status} />
        </span>
      </button>
    </li>
  )
})

function SimpleRow({
  selected,
  onClick,
  title,
  detail,
}: {
  selected: boolean
  onClick: () => void
  title: ReactNode
  detail?: string
}) {
  const ref = useVisible(selected)
  return (
    <li>
      <button
        ref={ref}
        type="button"
        aria-current={selected || undefined}
        onClick={onClick}
        className={cx(ROW, 'block!', selected ? 'bg-text text-bg [&_.text-muted]:text-bg' : 'hover:bg-hover')}
      >
        <span className="line-clamp-2 break-words">{title}</span>
        {detail && <span className="block truncate font-mono text-xs text-muted">{detail}</span>}
      </button>
    </li>
  )
}

const Scope = ({ children }: { children: ReactNode }) => (
  <p className="shrink-0 border-b px-2 py-1.5 text-sm text-muted">{children}</p>
)

function Unmatched({ report, selection, onSelect }: Props) {
  return (
    <>
      <Scope>Without a counterpart, only in the areas around the differences.</Scope>
      {report.unmatched.length === 0 ? (
        <p className="p-3">None.</p>
      ) : (
        <div className="min-h-0 flex-1 overflow-auto">
          {(['reference', 'target'] as const).map((side) => {
            const items = report.unmatched
              .map((u, index) => ({ u, index }))
              .filter(({ u }) => u.side === side)
            if (!items.length) return null
            return (
              <section key={side} aria-label={`Only in the ${side}`}>
                <h2 className="border-b bg-surface px-2 py-1 text-sm font-medium">
                  Only in the {side} <span className="font-mono text-muted">{items.length}</span>
                </h2>
                <ol>
                  {items.map(({ u, index }) => (
                    <SimpleRow
                      key={index}
                      selected={selection?.kind === 'unmatched' && selection.index === index}
                      onClick={() => onSelect({ kind: 'unmatched', index })}
                      title={
                        <>
                          <span className="font-mono text-sm">{u.element.tag}</span>{' '}
                          {u.element.name || u.element.text}
                        </>
                      }
                      detail={u.element.selector}
                    />
                  ))}
                </ol>
              </section>
            )
          })}
        </div>
      )}
    </>
  )
}

function CodeOnly({ report, selection, onSelect }: Props) {
  return (
    <>
      <Scope>Differ in code but not in pixels, only in the areas around the differences.</Scope>
      {report.implementation.length === 0 ? (
        <p className="p-3">None.</p>
      ) : (
        <ol className="min-h-0 flex-1 overflow-auto">
          {report.implementation.map((note, index) => (
            <SimpleRow
              key={index}
              selected={selection?.kind === 'note' && selection.index === index}
              onClick={() => onSelect({ kind: 'note', index })}
              title={note.summary}
              detail={note.target?.selector ?? note.reference?.selector}
            />
          ))}
        </ol>
      )}
    </>
  )
}

/** Everything the pixels showed, for debugging: also what the findings leave out. */
function Raw({ report, selection, onSelect }: Props) {
  const suppressed = report.suppressed ?? []
  const total = report.suppressedTotal ?? suppressed.length
  const owners = new Map<string, string[]>()
  for (const f of report.findings) for (const r of f.regions) owners.set(r, [...(owners.get(r) ?? []), f.id])
  const ownersOf = (id: string) => {
    const all = owners.get(id)
    if (!all) return 'in no finding'
    return all.slice(0, 3).join(', ') + (all.length > 3 ? ` and ${all.length - 3} more` : '')
  }
  const heading = 'border-b bg-surface px-2 py-1 text-sm font-medium'
  return (
    <>
      <Scope>For debugging. Select a row to outline it on the page.</Scope>
      <div className="min-h-0 flex-1 overflow-auto">
        <section aria-label="Suppressed differences">
          <h2 className={heading}>
            Suppressed{' '}
            <span className="font-mono text-muted">
              {total > suppressed.length ? `${suppressed.length} of ${total}` : total}
            </span>
          </h2>
          <ol>
            {suppressed.map((s, index) => (
              <SimpleRow
                key={index}
                selected={selection?.kind === 'suppressed' && selection.index === index}
                onClick={() => onSelect({ kind: 'suppressed', index })}
                title={
                  <>
                    {s.reason || 'No reason given'}
                    {s.by && <span className="text-muted">, explained by {s.by}</span>}
                  </>
                }
                detail={[s.element?.selector, s.regions?.join(', ')].filter(Boolean).join(' · ')}
              />
            ))}
          </ol>
        </section>
        <section aria-label="Pixel regions">
          <h2 className={heading}>
            Pixel regions <span className="font-mono text-muted">{report.regions.length}</span>
          </h2>
          <ol>
            {report.regions.map((r, index) => {
              const rect = r.target ?? r.reference
              return (
                <SimpleRow
                  key={r.id}
                  selected={selection?.kind === 'region' && selection.index === index}
                  onClick={() => onSelect({ kind: 'region', index })}
                  title={
                    <>
                      <span className="font-mono text-sm">{r.id}</span> {formatInt(r.changedPixels)} px
                      <span className="text-muted">, {ownersOf(r.id)}</span>
                    </>
                  }
                  detail={rect && `x ${px(rect.x)} y ${px(rect.y)}, ${px(rect.w)} × ${px(rect.h)}`}
                />
              )
            })}
          </ol>
        </section>
      </div>
    </>
  )
}

function Capture({ report: r }: { report: Report }) {
  const o = r.options
  const seconds = (ns: number) => formatDuration(ns / 1e6)
  const rows = (items: [string, ReactNode][]) => (
    <dl className="grid grid-cols-[7.5rem_minmax(0,1fr)] gap-x-2 gap-y-0.5 text-sm">
      {items.map(([label, value]) => (
        <div key={label} className="contents">
          <dt className="text-muted">{label}</dt>
          <dd className="font-mono wrap-anywhere">{value}</dd>
        </div>
      ))}
    </dl>
  )
  const side = (name: string, s: Report['reference']) => (
    <section className="border-b p-3">
      <h3 className="mb-1 font-medium">{name}</h3>
      {rows([
        ['URL', s.url],
        ...(s.finalUrl && s.finalUrl !== s.url
          ? ([['Redirected to', s.finalUrl]] as [string, string][])
          : []),
        ['Title', s.title || 'None'],
        ['Captured', formatDateTime(s.capturedAt)],
        ['Screenshot', `${s.width} × ${s.height}`],
      ])}
    </section>
  )
  return (
    <>
      {r.warnings.length > 0 && (
        <section className="border-b p-3">
          <h3 className="mb-1 font-medium">Warnings</h3>
          <ul className="list-disc space-y-1 pl-4">
            {r.warnings.map((w, i) => (
              <li key={i} className="break-words">
                {w}
              </li>
            ))}
          </ul>
        </section>
      )}
      <section className="border-b p-3">
        <h3 className="mb-1 font-medium">Pixels</h3>
        {rows([
          ['Similarity', formatSimilarity(r.summary.similarity)],
          ['Without alignment', formatSimilarity(r.summary.rawSimilarity)],
          ['Changed', formatInt(r.summary.changedPixels)],
          ['Compared', formatInt(r.summary.comparedPixels)],
          ['Ignored', formatInt(r.summary.ignoredPixels)],
          ['Regions', formatInt(r.summary.regions)],
        ])}
      </section>
      {side('Reference', r.reference)}
      {side('Target', r.target)}
      {!isClean(r) && (
        <section className="border-b p-3">
          <h3 className="mb-1 font-medium">Elements in the investigated areas</h3>
          {rows([
            ['Matched', formatInt(r.summary.matchedElements)],
            ['Only reference', formatInt(r.summary.unmatchedReference)],
            ['Only target', formatInt(r.summary.unmatchedTarget)],
            ['Code only', formatInt(r.summary.implementationOnly)],
          ])}
        </section>
      )}
      <section className="p-3">
        <h3 className="mb-1 font-medium">Environment</h3>
        {rows([
          ['Viewport', `${viewportSize(o.viewport)}${o.viewport.mobile ? ' mobile' : ''}`],
          ['Color scheme', o.colorScheme],
          ['Threshold', o.threshold],
          ['Wait', `${o.waitUntil} + ${seconds(o.waitExtra)}`],
          ...(o.ignoreSelectors?.length
            ? ([['Ignored', o.ignoreSelectors.join(', ')]] as [string, string][])
            : []),
          ...(o.hideSelectors?.length
            ? ([['Hidden', o.hideSelectors.join(', ')]] as [string, string][])
            : []),
          ...(o.userAgent ? ([['User agent', o.userAgent]] as [string, string][]) : []),
          ['Browser', r.browser],
          ['Tool', r.tool],
          ['Duration', formatDuration(r.durationMs)],
          ['Report id', r.id],
        ])}
      </section>
    </>
  )
}
