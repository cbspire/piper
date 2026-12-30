import { ArrowRight, X } from 'lucide-react'
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent,
} from 'react'
import { api } from '../api/client'
import type { ComparisonRecord, CreateRequest, Credentials, Report, Verification } from '../api/types'
import { Header } from '../components/Header'
import { Button, cx, IconButton, Notice } from '../components/ui'
import { announce } from '../lib/announce'
import { applyFilters, neighbour, NO_FILTERS } from '../lib/filters'
import { formFrom } from '../lib/form'
import { formatSimilarity, plural, shortUrl } from '../lib/format'
import { useEvent, useKeys, useMediaQuery, useStored } from '../lib/hooks'
import { navigate, setParam, useParam } from '../lib/router'
import { rememberRequest, requestOf, setDraft } from '../lib/session'
import { Canvas, type CanvasHandle } from './Canvas'
import {
  geometryOf,
  parseView,
  placeFinding,
  placePair,
  placeRegions,
  union,
  VIEWS,
  type Placed,
  type Selection,
  type ViewMode,
} from './geometry'
import { CombinedInspector, FindingInspector, NoteInspector, UnmatchedInspector } from './Inspector'
import { BOX_LABEL, BOX_MODES, type BoxMode } from './labels'
import { Progress, Stopped } from './Progress'
import { isClean, Sidebar } from './Sidebar'
import { Toolbar } from './Toolbar'
import { isActive, isVerifying, useComparison } from './useComparison'
import { ZoomStore } from './zoomStore'

export function Workspace({ id, onHelp }: { id: string; onHelp: () => void }) {
  const { record, group, report, error, retry, setRecord, setReport } = useComparison(id)
  const [failure, setFailure] = useState<string>()
  const [dismissed, setDismissed] = useState<string>()
  const [busy, setBusy] = useState(false)

  useEffect(() => {
    document.title = record ? `${shortUrl(record.reference)} – Piper` : 'Piper'
  }, [record])

  const verifying = !!record && isVerifying(record)
  const wasVerifying = useRef(false)
  useEffect(() => {
    if (wasVerifying.current !== verifying)
      announce(verifying ? 'Verifying the fixes.' : 'Verification ended.')
    wasVerifying.current = verifying
  }, [verifying])

  // Never stored by the server, so they are sent again while this session remembers them.
  const credentials = record && requestOf(record.group)?.credentials?.target
  const verification = async (start: boolean) => {
    setBusy(true)
    setFailure(undefined)
    setDismissed(undefined)
    try {
      setRecord(await (start ? api.verifyAll(id, credentials) : api.cancel(id)))
      retry()
    } catch (e) {
      setFailure((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  const siblings = group.length ? group : record ? [record] : []

  const rerunRequest = (r: ComparisonRecord): CreateRequest | undefined => {
    // The request of this session still has the headers and cookies.
    const remembered = requestOf(r.group)
    if (remembered) return remembered
    if (!report) return undefined
    return {
      reference: r.reference,
      target: r.target,
      ...(r.project ? { project: r.project } : {}),
      viewports: siblings.map((s) => s.viewport),
      options: report.options,
    }
  }
  const rerun = async (r: ComparisonRecord) => {
    const request = rerunRequest(r)
    if (!request) return
    setBusy(true)
    setFailure(undefined)
    try {
      const created = await api.create(request)
      rememberRequest(created.group, request)
      const same =
        created.comparisons.find((c) => c.viewport.name === r.viewport.name) ?? created.comparisons[0]
      if (same) navigate(`/c/${encodeURIComponent(same.id)}`)
    } catch (e) {
      setFailure((e as Error).message)
      setBusy(false)
    }
  }
  const edit = (r: ComparisonRecord) => {
    const remembered = requestOf(r.group)
    setDraft(
      formFrom(
        r,
        remembered?.options ?? report?.options,
        siblings.map((s) => s.viewport),
      ),
    )
    navigate('/')
  }

  /** The server stores the measure of a proposed fix; the status of its cause can change with it. */
  const onVerified = async (finding: string, result: Verification) => {
    const fresh = await api.report(id).catch(() => null)
    setReport((r) => {
      if (fresh) return fresh
      const findings = r.findings.map((f) =>
        f.id === finding && f.fix ? { ...f, fix: { ...f.fix, verification: result } } : f,
      )
      return { ...r, findings }
    })
  }
  const problem = failure ?? (report && !verifying && record?.error !== dismissed ? record?.error : undefined)

  return (
    <div className={cx('flex flex-col', report ? 'h-dvh overflow-hidden' : 'min-h-dvh')}>
      <Header onHelp={onHelp}>{record && report && <Headline record={record} report={report} />}</Header>
      {problem && (
        <div className="p-2">
          <Notice role="alert">
            <div className="flex items-start justify-between gap-2">
              <p className="min-w-0 wrap-anywhere">{problem}</p>
              <IconButton
                icon={X}
                label="Dismiss"
                className="h-5!"
                onClick={() => {
                  setFailure(undefined)
                  setDismissed(record?.error)
                }}
              />
            </div>
          </Notice>
        </div>
      )}
      {report && record ? (
        <Result
          record={record}
          group={siblings}
          report={report}
          busy={busy}
          onRerun={() => void rerun(record)}
          onEdit={() => edit(record)}
          onVerified={(f, v) => void onVerified(f, v)}
          verifying={verifying}
          credentials={credentials}
          onVerify={() => void verification(true)}
          onCancelVerify={() => void verification(false)}
        />
      ) : error ? (
        <main className="mx-auto w-full max-w-xl px-4 pt-[12vh]">
          <h1 className="mb-3 text-lg font-semibold">Comparison not available</h1>
          <Notice role="alert">{error}</Notice>
          <div className="mt-4 flex gap-2">
            <Button onClick={retry}>Retry</Button>
            <Button onClick={() => navigate('/')}>New comparison</Button>
          </div>
        </main>
      ) : !record || record.status === 'done' ? (
        <main className="p-4 text-muted">
          <h1 className="sr-only">Comparison</h1>
          Loading…
        </main>
      ) : isActive(record) ? (
        <Progress record={record} onChange={setRecord} />
      ) : (
        <Stopped
          record={record}
          onRerun={rerunRequest(record) && (() => void rerun(record))}
          onEdit={() => edit(record)}
        />
      )}
    </div>
  )
}

function Headline({ record, report }: { record: ComparisonRecord; report: Report }) {
  return (
    <div className="flex items-center gap-4">
      <h1
        className="flex min-w-0 items-center gap-1.5 font-mono text-sm"
        title={`${record.reference}\n${record.target}`}
      >
        <span className="truncate">{shortUrl(record.reference)}</span>
        <ArrowRight size={12} role="img" aria-label="compared with" className="shrink-0 text-muted" />
        <span className="truncate">{shortUrl(record.target)}</span>
      </h1>
      <p className="shrink-0 whitespace-nowrap max-md:hidden">
        {formatSimilarity(report.summary.similarity)} similar
        <span className="text-muted">, {plural(report.findings.length, 'difference')}</span>
      </p>
    </div>
  )
}

const INSPECTOR = { min: 320, max: 720, initial: 400 }
type MobileTab = 'list' | 'canvas' | 'inspector'
const NONE: Placed[] = []

function Result({
  record,
  group,
  report,
  busy,
  onRerun,
  onEdit,
  onVerified,
  verifying,
  credentials,
  onVerify,
  onCancelVerify,
}: {
  record: ComparisonRecord
  group: ComparisonRecord[]
  report: Report
  busy: boolean
  onRerun: () => void
  onEdit: () => void
  onVerified: (finding: string, verification: Verification) => void
  verifying: boolean
  credentials?: Credentials
  onVerify: () => void
  onCancelVerify: () => void
}) {
  const wide = useMediaQuery('(min-width: 1024px)')
  const small = useMediaQuery('(max-width: 639px)')
  const view = parseView(useParam('view')) ?? (small ? 'slider' : 'side')
  const findingId = useParam('f')
  const [other, setOther] = useState<Exclude<Selection, { kind: 'finding' }> | null>(null)
  const [filters, setFilters] = useState(NO_FILTERS)
  const [boxes, setBoxes] = useState<BoxMode>('selected')
  const [preview, setPreview] = useState<string | null>(null)
  const [collapsed, setCollapsed] = useState(false)
  const [tab, setTab] = useState<MobileTab>('canvas')
  const [width, setWidth] = useStored('piper-inspector', INSPECTOR.initial)
  const [zoom] = useState(() => new ZoomStore())
  const canvas = useRef<CanvasHandle>(null)
  const search = useRef<HTMLInputElement>(null)

  const { bands, options, reference, target, regions, findings } = report
  // Not the whole report: a verification must not redraw the canvas.
  const geometry = useMemo(
    () => geometryOf({ bands, options, reference, target } as Report),
    [bands, options, reference, target],
  )
  const byId = useMemo(() => new Map(regions.map((r) => [r.id, r])), [regions])
  const placed = useMemo(
    () => new Map(findings.map((f) => [f.id, placeFinding(geometry.axis, f, byId)])),
    [geometry, byId, findings],
  )
  const visible = useMemo(() => applyFilters(findings, filters), [findings, filters])

  const nextBoxes = () => {
    const next = BOX_MODES[(BOX_MODES.indexOf(boxes) + 1) % BOX_MODES.length]!
    setBoxes(next)
    announce(BOX_LABEL[next])
  }

  const finding = findings.find((f) => f.id === findingId)
  const selection: Selection | null = finding ? { kind: 'finding', id: finding.id } : other
  const item = other?.kind === 'unmatched' ? report.unmatched[other.index] : undefined
  const note = other?.kind === 'note' ? report.implementation[other.index] : undefined
  const raw = useMemo(() => {
    const ids = finding
      ? finding.regions
      : other?.kind === 'region'
        ? [regions[other.index]?.id ?? '']
        : other?.kind === 'suppressed'
          ? (report.suppressed?.[other.index]?.regions ?? [])
          : []
    return placeRegions(geometry.axis, ids, byId)
  }, [geometry, finding, other, regions, report.suppressed, byId])
  const extra = useMemo(() => {
    if (item) return placePair(geometry.axis, { [item.side]: item.element })
    if (note) return placePair(geometry.axis, note)
    if (finding || !raw.length) return undefined
    return { reference: union(raw.map((r) => r.reference)), target: union(raw.map((r) => r.target)) }
  }, [geometry, item, note, finding, raw])
  const occurrences = useMemo(
    () => finding?.occurrences?.map((o) => placePair(geometry.axis, o)) ?? NONE,
    [geometry, finding],
  )

  const select = useCallback((next: Selection | null) => {
    setPreview(null)
    setOther(next && next.kind !== 'finding' ? next : null)
    setParam('f', next?.kind === 'finding' ? next.id : null)
    if (next) setCollapsed(false)
  }, [])
  const selectFromList = useCallback(
    (next: Selection) => {
      select(next)
      setTab(next.kind === 'region' || next.kind === 'suppressed' ? 'canvas' : 'inspector')
    },
    [select],
  )
  const selectOnCanvas = useCallback((id: string) => select({ kind: 'finding', id }), [select])

  const ids = visible.map((f) => f.id)
  const step = (direction: 1 | -1) => {
    const next = neighbour(ids, finding?.id ?? null, direction)
    if (next) select({ kind: 'finding', id: next })
  }
  const setView = (next: ViewMode) => setParam('view', next)

  // Follows the selection wherever it comes from: list, box, key or URL.
  const focus = finding ? placed.get(finding.id) : extra
  const revealed = useEvent(() => {
    if (focus) canvas.current?.reveal(focus)
  })
  const key = selection
    ? selection.kind === 'finding'
      ? selection.id
      : `${selection.kind}${'index' in selection ? selection.index : ''}`
    : ''
  useEffect(() => {
    if (key) revealed()
  }, [key, revealed])

  useKeys((pressed) => {
    const number = Number(pressed)
    const mode = VIEWS[number - 1]
    if (mode) {
      setView(mode.value)
      return true
    }
    switch (pressed) {
      case 'n':
      case 'j':
        step(1)
        return true
      case 'p':
      case 'k':
        step(-1)
        return true
      case '+':
      case '=':
        zoom.step(1)
        return true
      case '-':
        zoom.step(-1)
        return true
      case '0':
        zoom.to(1)
        return true
      case 'f':
        zoom.toFit()
        return true
      case 'b':
        nextBoxes()
        return true
      case 'i':
        setCollapsed(!collapsed)
        return true
      case '/':
        setTab('list')
        requestAnimationFrame(() => search.current?.focus())
        return true
      case 'Escape':
        if (!selection || document.querySelector(':popover-open')) return false
        select(null)
        setTab('canvas')
        return true
    }
    return false
  })

  const close = () => {
    select(null)
    setTab('canvas')
  }
  const inspector = finding ? (
    <FindingInspector
      key={finding.id}
      comparison={record.id}
      finding={finding}
      regions={regions}
      credentials={credentials}
      locked={verifying}
      onVerified={onVerified}
      onClose={close}
    />
  ) : item ? (
    <UnmatchedInspector item={item} onClose={close} />
  ) : note ? (
    <NoteInspector note={note} onClose={close} />
  ) : other?.kind === 'combined' && report.combinedFix ? (
    <CombinedInspector
      fix={report.combinedFix}
      findings={findings}
      onSelect={(id) => select({ kind: 'finding', id })}
      onClose={close}
    />
  ) : null

  const clean = isClean(report)
  const show = (name: MobileTab) =>
    wide ? name !== 'inspector' || (!!inspector && !collapsed) : tab === name

  return (
    <main className="flex min-h-0 flex-1 flex-col">
      <Toolbar
        record={record}
        group={group}
        view={view}
        onView={setView}
        zoom={zoom}
        position={finding ? ids.indexOf(finding.id) + 1 : 0}
        total={ids.length}
        onStep={step}
        boxes={boxes}
        onBoxes={nextBoxes}
        onRerun={onRerun}
        verifiable={findings.some((f) => f.fix ?? f.alternatives?.length)}
        verifying={verifying}
        onVerify={onVerify}
        onCancelVerify={onCancelVerify}
        onEdit={onEdit}
        busy={busy}
      />
      {!wide && (
        <div role="group" aria-label="Panel" className="grid shrink-0 grid-cols-3 border-b">
          {(
            [
              ['list', clean ? 'Result' : `Report, ${visible.length}`],
              ['canvas', 'Canvas'],
              ['inspector', 'Inspector'],
            ] as const
          ).map(([value, label]) => (
            <button
              key={value}
              type="button"
              aria-pressed={tab === value}
              disabled={value === 'inspector' && !inspector}
              onClick={() => setTab(value)}
              className={cx(
                'relative h-9 focus-visible:-outline-offset-2 disabled:opacity-50',
                tab === value
                  ? 'font-medium after:absolute after:inset-x-3 after:-bottom-px after:h-0.5 after:bg-accent'
                  : 'text-muted',
              )}
            >
              {label}
            </button>
          ))}
        </div>
      )}
      <div className="flex min-h-0 flex-1">
        <aside aria-label="Report" hidden={!show('list')} className="w-80 shrink-0 max-lg:w-full lg:border-r">
          <Sidebar
            report={report}
            visible={visible}
            filters={filters}
            onFilters={setFilters}
            selection={selection}
            onSelect={selectFromList}
            onPreview={setPreview}
            searchRef={search}
          />
        </aside>
        <div hidden={!show('canvas')} className="min-w-0 flex-1">
          <div className="flex h-full flex-col">
            <div className="min-h-0 flex-1">
              <Canvas
                ref={canvas}
                report={report}
                geometry={geometry}
                view={view}
                zoom={zoom}
                findings={visible}
                placed={placed}
                selectedId={finding?.id ?? null}
                previewId={preview}
                extra={extra}
                occurrences={occurrences}
                regions={raw.length > 1 ? raw : NONE}
                boxes={boxes}
                onSelect={selectOnCanvas}
              />
            </div>
            {!wide && finding && (
              <div className="flex shrink-0 items-center gap-2 border-t p-2">
                <p className="line-clamp-2 min-w-0 flex-1">{finding.title}</p>
                <Button onClick={() => setTab('inspector')}>Details</Button>
              </div>
            )}
          </div>
        </div>
        {show('inspector') && inspector && (
          <>
            {wide && <Resizer width={width} onWidth={setWidth} />}
            <aside
              aria-label="Inspector"
              className="shrink-0 max-lg:w-full!"
              style={{ width: `min(${width}px, 50vw)` }}
            >
              {inspector}
            </aside>
          </>
        )}
      </div>
    </main>
  )
}

function Resizer({ width, onWidth }: { width: number; onWidth: (width: number) => void }) {
  const set = (next: number) => onWidth(Math.round(Math.min(INSPECTOR.max, Math.max(INSPECTOR.min, next))))
  const keys = (event: KeyboardEvent) => {
    const next = {
      ArrowLeft: width + 24,
      ArrowRight: width - 24,
      Home: INSPECTOR.min,
      End: INSPECTOR.max,
    }[event.key]
    if (next === undefined) return
    event.preventDefault()
    set(next)
  }
  const drag = (event: PointerEvent) => {
    if (event.currentTarget.hasPointerCapture(event.pointerId)) set(window.innerWidth - event.clientX)
  }
  return (
    <div
      role="separator"
      tabIndex={0}
      aria-label="Width of the inspector"
      aria-orientation="vertical"
      aria-valuemin={INSPECTOR.min}
      aria-valuemax={INSPECTOR.max}
      aria-valuenow={width}
      onKeyDown={keys}
      onDoubleClick={() => onWidth(INSPECTOR.initial)}
      onPointerDown={(e) => {
        e.preventDefault()
        e.currentTarget.setPointerCapture(e.pointerId)
      }}
      onPointerMove={drag}
      className="relative z-20 w-px shrink-0 cursor-col-resize touch-none bg-line before:absolute before:inset-y-0 before:-inset-x-1 hover:bg-accent"
    />
  )
}
