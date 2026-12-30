import { ChevronDown, ListFilter, Search, TriangleAlert } from 'lucide-react'
import { memo, useEffect, useRef, type KeyboardEvent, type ReactNode, type Ref } from 'react'
import type { Category, Finding, Report, Severity } from '../api/types'
import { CauseIcon, SeverityIcon, TextLink } from '../components/marks'
import { Button } from '../components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from '../components/ui/dropdown-menu'
import { CONTROL, NativeSelect } from '../components/ui/field'
import { Popover, PopoverContent, PopoverTrigger } from '../components/ui/popover'
import { cn } from '../lib/cn'
import { CATEGORIES, countFilters, NO_FILTERS, SEVERITIES, type Filters } from '../lib/filters'
import {
  CATEGORY_LABEL,
  formatChange,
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

export type ListName = 'findings' | 'unmatched' | 'code' | 'raw' | 'capture'

interface Props {
  report: Report
  list: ListName
  onList: (list: ListName) => void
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
  const { report, list, onList } = props
  if (isClean(report)) return <Clean report={report} />
  const lists: { value: ListName; label: string; count?: number }[] = [
    { value: 'findings', label: 'Differences', count: report.findings.length },
    { value: 'unmatched', label: 'Unmatched elements', count: report.unmatched.length },
    { value: 'code', label: 'Code only', count: report.implementation.length },
    {
      value: 'raw',
      label: 'Raw pixel data',
      count: report.regions.length + (report.suppressedTotal ?? report.suppressed?.length ?? 0),
    },
    { value: 'capture', label: 'Capture details' },
  ]
  const current = lists.find((l) => l.value === list)
  return (
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex h-9 shrink-0 items-center gap-1 pr-3 pl-2">
        <h2 className="contents">
          <DropdownMenu>
            <DropdownMenuTrigger asChild>
              <Button variant="ghost" className="min-w-0 shrink px-2 text-lg font-semibold">
                <span className="truncate">{current?.label}</span>{' '}
                {current?.count !== undefined && (
                  <span className="text-base font-normal text-muted">{formatInt(current.count)}</span>
                )}
                <ChevronDown size={14} aria-hidden className="text-muted" />
              </Button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="start" className="w-56">
              <DropdownMenuRadioGroup value={list} onValueChange={(v) => onList(v as ListName)}>
                {lists.map((l) => (
                  <DropdownMenuRadioItem key={l.value} value={l.value}>
                    {l.label}{' '}
                    {l.count !== undefined && <span className="text-muted">{formatInt(l.count)}</span>}
                  </DropdownMenuRadioItem>
                ))}
              </DropdownMenuRadioGroup>
            </DropdownMenuContent>
          </DropdownMenu>
        </h2>
        <span className="flex-1" />
        {report.warnings.length > 0 && (
          <Button
            variant="ghost"
            size="icon-sm"
            aria-label={`${plural(report.warnings.length, 'warning')}, show the capture details`}
            title={plural(report.warnings.length, 'warning')}
            onClick={() => onList('capture')}
            className="text-warn"
          >
            <TriangleAlert size={14} strokeWidth={1.75} aria-hidden />
          </Button>
        )}
        <p className="shrink-0 text-muted">{formatSimilarity(report.summary.similarity)} similar</p>
      </div>
      {list === 'findings' && <Findings {...props} />}
      {list === 'unmatched' && <Unmatched {...props} />}
      {list === 'code' && <CodeOnly {...props} />}
      {list === 'raw' && <Raw {...props} />}
      {list === 'capture' && (
        <div className="min-h-0 flex-1 overflow-auto px-4 pt-2">
          <Capture report={report} />
        </div>
      )}
    </div>
  )
}

function Clean({ report }: { report: Report }) {
  return (
    <div className="h-full overflow-auto px-4 pt-1">
      <div className="mb-6">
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

function FilterMenu({ report, filters, onFilters }: Pick<Props, 'report' | 'filters' | 'onFilters'>) {
  const counts = countFilters(report.findings, filters)
  const active = filters.severities.length + (filters.category ? 1 : 0) + (filters.fixable ? 1 : 0)
  const toggle = (severity: Severity) =>
    onFilters({
      ...filters,
      severities: filters.severities.includes(severity)
        ? filters.severities.filter((s) => s !== severity)
        : [...filters.severities, severity],
    })
  return (
    <Popover>
      <PopoverTrigger asChild>
        <Button
          variant={active ? 'secondary' : 'ghost'}
          size="icon"
          aria-label={active ? `Filter, ${active} active` : 'Filter'}
          title="Filter"
          className="h-8 w-auto min-w-8 px-2"
        >
          <ListFilter size={15} strokeWidth={1.75} aria-hidden />
          {active > 0 && active}
        </Button>
      </PopoverTrigger>
      <PopoverContent aria-label="Filter">
        <div role="group" aria-label="Severity" className="grid grid-cols-2 gap-1">
          {SEVERITIES.map((s) => {
            const pressed = filters.severities.includes(s)
            return (
              <button
                key={s}
                type="button"
                aria-pressed={pressed}
                aria-label={`${SEVERITY_LABEL[s]}, ${counts.severities[s]}`}
                onClick={() => toggle(s)}
                className="flex h-7 items-center gap-2 rounded-md px-2 hover:bg-fill aria-pressed:bg-fill-hover aria-pressed:font-medium"
              >
                <SeverityIcon severity={s} />
                {SEVERITY_LABEL[s]}
                <span className="ml-auto font-normal text-muted">{counts.severities[s]}</span>
              </button>
            )
          })}
        </div>
        <NativeSelect
          aria-label="Category"
          value={filters.category}
          onChange={(e) => onFilters({ ...filters, category: e.target.value as Category | '' })}
          className="mt-3"
        >
          <option value="">All types ({counts.allCategories})</option>
          {CATEGORIES.filter((c) => counts.categories[c] > 0 || c === filters.category).map((c) => (
            <option key={c} value={c}>
              {CATEGORY_LABEL[c]} ({counts.categories[c]})
            </option>
          ))}
        </NativeSelect>
        <button
          type="button"
          aria-pressed={filters.fixable}
          aria-label={`With a CSS fix, ${counts.fixable}`}
          onClick={() => onFilters({ ...filters, fixable: !filters.fixable })}
          className="mt-3 flex h-7 w-full items-center gap-2 rounded-md px-2 hover:bg-fill aria-pressed:bg-fill-hover aria-pressed:font-medium"
        >
          With a CSS fix
          <span className="ml-auto font-normal text-muted">{counts.fixable}</span>
        </button>
        <Button
          disabled={!active}
          onClick={() => onFilters({ ...NO_FILTERS, query: filters.query })}
          className="mt-3 w-full"
        >
          Clear
        </Button>
      </PopoverContent>
    </Popover>
  )
}

/** The arrow keys move through a list; Tab leaves it. */
function moveFocus(event: KeyboardEvent<HTMLElement>) {
  const step = { ArrowDown: 1, ArrowUp: -1 }[event.key]
  const buttons = [...event.currentTarget.querySelectorAll('button')]
  const index = buttons.indexOf(document.activeElement as HTMLButtonElement)
  const next = step === undefined || index < 0 ? undefined : buttons[index + step]
  if (!next) return
  event.preventDefault()
  next.focus()
}

function Findings({ report, visible, filters, onFilters, selection, onSelect, onPreview, searchRef }: Props) {
  const selectedId = selection?.kind === 'finding' ? selection.id : null
  const combined = report.combinedFix
  return (
    <>
      <div className="flex shrink-0 gap-1.5 px-3 pt-1 pb-2">
        <div className="relative min-w-0 flex-1">
          <Search size={14} aria-hidden className="absolute top-2.25 left-2.5 text-muted" />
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
            className={cn(CONTROL, 'h-8 pr-1.5 pl-8')}
          />
        </div>
        <FilterMenu report={report} filters={filters} onFilters={onFilters} />
      </div>
      {combined && (
        <div className="shrink-0 px-2 pb-1">
          <button
            type="button"
            aria-current={selection?.kind === 'combined' || undefined}
            onClick={() => onSelect({ kind: 'combined' })}
            className="flex w-full items-baseline justify-between gap-3 rounded-md bg-good-fill px-2 py-1.5 text-left aria-[current]:ring-1 aria-[current]:ring-good"
          >
            <span>
              <span className="block font-medium">Combined fix</span>
              <span className="block text-sm">{plural(combined.findings.length, 'finding')}</span>
            </span>
            <span className="text-right">
              <span className="block font-medium">
                {formatChange(combined.beforePixels, combined.afterPixels)}
              </span>
              <span className="block text-sm">
                {formatInt(combined.beforePixels)} → {formatInt(combined.afterPixels)} px
              </span>
            </span>
          </button>
        </div>
      )}
      {visible.length ? (
        <ol aria-label="Differences" onKeyDown={moveFocus} className="min-h-0 flex-1 overflow-auto px-2 pb-2">
          {visible.map((f) => (
            <FindingRow
              key={f.id}
              finding={f}
              total={report.summary.changedPixels}
              selected={f.id === selectedId}
              onSelect={onSelect}
              onPreview={onPreview}
            />
          ))}
        </ol>
      ) : (
        <div className="px-4 py-2 text-muted">
          {report.findings.length ? (
            <>
              No difference matches. <TextLink onClick={() => onFilters(NO_FILTERS)}>Clear filters</TextLink>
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

const ROW =
  'flex w-full rounded-md px-2 py-1.5 text-left hover:bg-fill focus-visible:-outline-offset-2 aria-[current]:bg-fill-hover'

function useVisible(selected: boolean) {
  const ref = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (selected) ref.current?.scrollIntoView({ block: 'nearest' })
  }, [selected])
  return ref
}

/** Share of all the changed pixels that the cause accounts for. */
function share(f: Finding, total: number): string {
  const value = total > 0 ? Math.min(1, (f.impact ?? f.changedPixels) / total) : 0
  return value > 0 && value < 0.01 ? '<1%' : `${Math.round(value * 100)}%`
}

const FindingRow = memo(function FindingRow({
  finding: f,
  total,
  selected,
  onSelect,
  onPreview,
}: {
  finding: Finding
  total: number
  selected: boolean
  onPreview: (id: string | null) => void
  onSelect: (selection: Selection) => void
}) {
  const ref = useVisible(selected)
  const count = 1 + (f.occurrences?.length ?? 0)
  return (
    <li className="finding-row">
      <button
        ref={ref}
        type="button"
        aria-current={selected || undefined}
        onClick={() => onSelect({ kind: 'finding', id: f.id })}
        onPointerEnter={() => onPreview(f.id)}
        onPointerLeave={() => onPreview(null)}
        onFocus={(e) => e.currentTarget.matches(':focus-visible') && onPreview(f.id)}
        onBlur={() => onPreview(null)}
        className={cn(ROW, 'gap-2')}
      >
        {/* The same tag as on the page. */}
        <span
          className={cn(
            'mt-px h-4.5 min-w-6 shrink-0 rounded-sm px-1 text-center text-xs leading-4.5 font-semibold',
            selected ? 'bg-mark text-white' : 'text-muted',
          )}
        >
          {f.id.replace(/^f/, '')}
        </span>
        <span className="min-w-0 flex-1">
          <span className="flex gap-3">
            <span className="line-clamp-2 min-w-0 flex-1 leading-4.5 font-medium wrap-break-word">
              {f.title}
            </span>
            <span className="shrink-0 text-right leading-4.5" title="Share of the changed pixels">
              {share(f, total)}
            </span>
          </span>
          <span className="mt-0.5 flex h-4 items-center gap-1.5 text-sm text-muted">
            <SeverityIcon severity={f.severity} />
            <span className="sr-only">{SEVERITY_LABEL[f.severity]}.</span>
            {CATEGORY_LABEL[f.category]}
            {count > 1 && <span>×{count}</span>}
            <span className="flex-1" />
            <CauseIcon status={f.cause.status} />
          </span>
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
        className={cn(ROW, 'block')}
      >
        <span className="line-clamp-2 wrap-break-word">{title}</span>
        {detail && <span className="block truncate text-sm text-muted">{detail}</span>}
      </button>
    </li>
  )
}

const Scope = ({ children }: { children: ReactNode }) => (
  <p className="shrink-0 px-4 pt-0.5 pb-2 text-sm text-muted">{children}</p>
)
const HEADING = 'px-2 pt-3 pb-1 font-semibold'

function Unmatched({ report, selection, onSelect }: Props) {
  return (
    <>
      <Scope>Without a counterpart, only in the areas around the differences.</Scope>
      {report.unmatched.length === 0 ? (
        <p className="px-4">None.</p>
      ) : (
        <div onKeyDown={moveFocus} className="min-h-0 flex-1 overflow-auto px-2 pb-2">
          {(['reference', 'target'] as const).map((side) => {
            const items = report.unmatched
              .map((u, index) => ({ u, index }))
              .filter(({ u }) => u.side === side)
            if (!items.length) return null
            return (
              <section key={side} aria-label={`Only in the ${side}`}>
                <h3 className={HEADING}>
                  Only in the {side} <span className="font-normal text-muted">{items.length}</span>
                </h3>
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
        <p className="px-4">None.</p>
      ) : (
        <ol onKeyDown={moveFocus} className="min-h-0 flex-1 overflow-auto px-2 pb-2">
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
  return (
    <>
      <Scope>For debugging. Select a row to outline it on the page.</Scope>
      <div onKeyDown={moveFocus} className="min-h-0 flex-1 overflow-auto px-2 pb-2">
        <section aria-label="Suppressed differences">
          <h3 className={HEADING}>
            Suppressed{' '}
            <span className="font-normal text-muted">
              {total > suppressed.length ? `${suppressed.length} of ${total}` : total}
            </span>
          </h3>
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
          <h3 className={HEADING}>
            Pixel regions <span className="font-normal text-muted">{report.regions.length}</span>
          </h3>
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
                      <span className="text-muted">{r.id}</span> {formatInt(r.changedPixels)} px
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
    <dl className="grid grid-cols-[7rem_minmax(0,1fr)] gap-x-3 gap-y-1">
      {items.map(([label, value]) => (
        <div key={label} className="contents">
          <dt className="text-muted">{label}</dt>
          <dd className="wrap-anywhere">{value}</dd>
        </div>
      ))}
    </dl>
  )
  const side = (name: string, s: Report['reference']) => (
    <section className="mb-6">
      <h3 className="mb-1.5 font-semibold">{name}</h3>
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
        <section className="mb-6">
          <h3 className="mb-1.5 font-semibold">Warnings</h3>
          <ul className="list-disc space-y-1 pl-4">
            {r.warnings.map((w, i) => (
              <li key={i} className="break-words">
                {w}
              </li>
            ))}
          </ul>
        </section>
      )}
      <section className="mb-6">
        <h3 className="mb-1.5 font-semibold">Pixels</h3>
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
        <section className="mb-6">
          <h3 className="mb-1.5 font-semibold">Elements in the investigated areas</h3>
          {rows([
            ['Matched', formatInt(r.summary.matchedElements)],
            ['Only reference', formatInt(r.summary.unmatchedReference)],
            ['Only target', formatInt(r.summary.unmatchedTarget)],
            ['Code only', formatInt(r.summary.implementationOnly)],
          ])}
        </section>
      )}
      <section className="mb-6">
        <h3 className="mb-1.5 font-semibold">Environment</h3>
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
