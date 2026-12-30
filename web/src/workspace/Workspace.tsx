import {
  ChevronLeft,
  ChevronRight,
  CircleQuestionMark,
  Download,
  FlaskConical,
  Maximize,
  Minus,
  PanelLeft,
  PanelRight,
  Pencil,
  Plus,
  RotateCw,
  Rows3,
  ScanLine,
  Search,
  SquareSplitHorizontal,
} from 'lucide-react'
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { api } from '../api/client'
import type { ComparisonRecord, CreateRequest, Credentials, Report, Verification } from '../api/types'
import { Header, themeActions } from '../components/Header'
import { Palette, type Action } from '../components/Palette'
import { Alert } from '../components/ui/alert'
import { Button } from '../components/ui/button'
import { announce } from '../lib/announce'
import { cn } from '../lib/cn'
import { applyFilters, neighbour, NO_FILTERS } from '../lib/filters'
import { formFrom } from '../lib/form'
import { shortUrl } from '../lib/format'
import { useEvent, useKeys, useMediaQuery, useStored } from '../lib/hooks'
import { navigate, setParam, useParam } from '../lib/router'
import { rememberRequest, requestOf, setDraft } from '../lib/session'
import { BOX_ICON, download, imageFiles, reportFiles } from './actions'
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
import { Resizer } from './Resizer'
import { isClean, Sidebar, type ListName } from './Sidebar'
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
    <div className={cn('flex flex-col', report ? 'h-dvh overflow-hidden' : 'min-h-dvh')}>
      {!(report && record) && <Header onHelp={onHelp} />}
      {problem && (
        <div className="pointer-events-none fixed inset-x-0 bottom-5 z-30 flex justify-center px-4">
          <div className="pointer-events-auto max-w-xl min-w-0 rounded-lg bg-raised shadow-float">
            <Alert
              role="alert"
              onDismiss={() => {
                setFailure(undefined)
                setDismissed(record?.error)
              }}
            >
              {problem}
            </Alert>
          </div>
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
          onHelp={onHelp}
        />
      ) : error ? (
        <main className="mx-auto w-full max-w-xl px-4 pt-[14vh]">
          <h1 className="mb-4 text-xl font-semibold">Comparison not available</h1>
          <Alert role="alert">{error}</Alert>
          <div className="mt-6 flex gap-2">
            <Button variant="default" size="lg" onClick={retry}>
              Retry
            </Button>
            <Button size="lg" onClick={() => navigate('/')}>
              New comparison
            </Button>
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

const LIST = { min: 240, max: 480, initial: 300 }
const INSPECTOR = { min: 320, max: 720, initial: 384 }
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
  onHelp,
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
  onHelp: () => void
}) {
  const wide = useMediaQuery('(min-width: 1024px)')
  const small = useMediaQuery('(max-width: 639px)')
  const view = parseView(useParam('view')) ?? (small ? 'slider' : 'side')
  const findingId = useParam('f')
  const [other, setOther] = useState<Exclude<Selection, { kind: 'finding' }> | null>(null)
  const [filters, setFilters] = useState(NO_FILTERS)
  const [boxes, setBoxes] = useState<BoxMode>('selected')
  const [preview, setPreview] = useState<string | null>(null)
  // Remembered as numbers, 1 for a panel that is hidden.
  const [listHidden, setListHidden] = useStored('piper-list-hidden', 0)
  const [inspectorHidden, setInspectorHidden] = useStored('piper-inspector-hidden', 0)
  const [listWidth, setListWidth] = useStored('piper-list', LIST.initial)
  const [focusMode, setFocusMode] = useState(false)
  const [list, setList] = useState<ListName>('findings')
  const [palette, setPalette] = useState(false)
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

  const changeBoxes = (mode: BoxMode) => {
    setBoxes(mode)
    announce(BOX_LABEL[mode])
  }
  const nextBoxes = () => changeBoxes(BOX_MODES[(BOX_MODES.indexOf(boxes) + 1) % BOX_MODES.length] ?? 'all')
  // Showing a panel leaves the focus mode, which hides both without forgetting them.
  const toggleList = () => {
    setListHidden(focusMode || listHidden ? 0 : 1)
    setFocusMode(false)
  }
  const toggleInspector = () => {
    setInspectorHidden(focusMode || inspectorHidden ? 0 : 1)
    setFocusMode(false)
  }
  const openList = (name: ListName) => {
    setList(name)
    setListHidden(0)
    setFocusMode(false)
    setTab('list')
  }
  const startSearch = () => {
    openList('findings')
    requestAnimationFrame(() => search.current?.focus())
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
  }, [])
  const selectFromList = useCallback(
    (next: Selection) => {
      select(next)
      setInspectorHidden(0)
      setTab(next.kind === 'region' || next.kind === 'suppressed' ? 'canvas' : 'inspector')
    },
    [select, setInspectorHidden],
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
        toggleInspector()
        return true
      case 'l':
        toggleList()
        return true
      case '.':
        setFocusMode(!focusMode)
        return true
      case '/':
        startSearch()
        return true
      case 'Escape':
        if (focusMode) {
          setFocusMode(false)
          return true
        }
        if (!selection) return false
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
  const show = (name: MobileTab) => {
    if (!wide) return tab === name
    if (name === 'canvas') return true
    if (focusMode) return false
    return name === 'list' ? !listHidden : !!inspector && !inspectorHidden
  }
  const verifiable = findings.some((f) => f.fix ?? f.alternatives?.length)
  const actions: Action[] = [
    ...VIEWS.map((v, i) => ({
      id: v.value,
      group: 'View',
      label: v.label,
      icon: SquareSplitHorizontal,
      keys: String(i + 1),
      run: () => setView(v.value),
    })),
    { id: 'fit', group: 'View', label: 'Fit to width', icon: ScanLine, keys: 'f', run: () => zoom.toFit() },
    { id: 'z100', group: 'View', label: 'Zoom to 100%', icon: ScanLine, keys: '0', run: () => zoom.to(1) },
    { id: 'in', group: 'View', label: 'Zoom in', icon: Plus, keys: '+', run: () => zoom.step(1) },
    { id: 'out', group: 'View', label: 'Zoom out', icon: Minus, keys: '-', run: () => zoom.step(-1) },
    ...BOX_MODES.map((mode) => ({
      id: `boxes-${mode}`,
      group: 'View',
      label: BOX_LABEL[mode],
      icon: BOX_ICON[mode],
      words: ['highlights', 'outlines'],
      run: () => changeBoxes(mode),
    })),
    {
      id: 'next',
      group: 'Differences',
      label: 'Next difference',
      icon: ChevronRight,
      keys: 'n',
      disabled: !ids.length,
      run: () => step(1),
    },
    {
      id: 'previous',
      group: 'Differences',
      label: 'Previous difference',
      icon: ChevronLeft,
      keys: 'p',
      disabled: !ids.length,
      run: () => step(-1),
    },
    ...(clean
      ? []
      : [
          {
            id: 'search',
            group: 'Differences',
            label: 'Search differences',
            icon: Search,
            keys: '/',
            run: startSearch,
          },
          ...(
            [
              ['unmatched', 'Unmatched elements'],
              ['code', 'Differences in code only'],
              ['raw', 'Raw pixel data'],
              ['capture', 'Capture details'],
            ] as const
          ).map(([name, label]) => ({
            id: name,
            group: 'Differences',
            label,
            icon: Rows3,
            run: () => openList(name),
          })),
        ]),
    {
      id: 'verify',
      group: 'Report',
      label: verifying ? 'Cancel the verification' : 'Verify fixes',
      icon: FlaskConical,
      disabled: busy || (!verifiable && !verifying),
      run: verifying ? onCancelVerify : onVerify,
    },
    { id: 'rerun', group: 'Report', label: 'Run again', icon: RotateCw, disabled: busy, run: onRerun },
    { id: 'edit', group: 'Report', label: 'Edit and run again', icon: Pencil, run: onEdit },
    ...[...reportFiles(record.id), ...imageFiles(record.id)].map((file) => ({
      id: `export-${file.label}`,
      group: 'Export',
      label: file.label,
      icon: Download,
      words: ['export', 'download'],
      run: () => download(file),
    })),
    ...(wide
      ? [
          {
            id: 'list',
            group: 'Window',
            label: 'Show or hide the list',
            icon: PanelLeft,
            keys: 'l',
            run: toggleList,
          },
          {
            id: 'inspector',
            group: 'Window',
            label: 'Show or hide the inspector',
            icon: PanelRight,
            keys: 'i',
            run: toggleInspector,
          },
          {
            id: 'focus',
            group: 'Window',
            label: 'Focus on the pages',
            icon: Maximize,
            keys: '.',
            run: () => setFocusMode(!focusMode),
          },
        ]
      : []),
    ...themeActions(),
    {
      id: 'help',
      group: 'Help',
      label: 'Keyboard shortcuts',
      icon: CircleQuestionMark,
      keys: '?',
      run: onHelp,
    },
  ]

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
        onBoxes={changeBoxes}
        onRerun={onRerun}
        verifiable={verifiable}
        verifying={verifying}
        onVerify={onVerify}
        onCancelVerify={onCancelVerify}
        onEdit={onEdit}
        busy={busy}
        panels={
          wide
            ? {
                list: show('list'),
                onList: toggleList,
                inspector: show('inspector'),
                onInspector: toggleInspector,
                inspectable: !!inspector,
                focus: focusMode,
                onFocus: () => setFocusMode(!focusMode),
              }
            : undefined
        }
        onRaw={() => openList('raw')}
        onPalette={() => setPalette(true)}
        onHelp={onHelp}
      />
      <Palette actions={actions} open={palette} onOpen={setPalette} />
      <div className="flex min-h-0 flex-1 pb-2 max-lg:pb-0">
        <aside
          aria-label="Report"
          hidden={!show('list')}
          className="shrink-0 max-lg:w-full!"
          style={{ width: `min(${listWidth}px, 30vw)` }}
        >
          <Sidebar
            report={report}
            list={list}
            onList={setList}
            visible={visible}
            filters={filters}
            onFilters={setFilters}
            selection={selection}
            onSelect={selectFromList}
            onPreview={setPreview}
            searchRef={search}
          />
        </aside>
        {wide && show('list') && (
          <Resizer
            side="left"
            label="Width of the list"
            range={LIST}
            width={listWidth}
            onWidth={setListWidth}
          />
        )}
        <div
          hidden={!show('canvas')}
          className={cn(
            'min-w-0 flex-1 max-lg:px-2',
            !show('list') && 'lg:pl-2',
            !show('inspector') && 'lg:pr-2',
          )}
        >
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
              <div className="flex shrink-0 items-center gap-3 px-1 pt-2">
                <p className="line-clamp-2 min-w-0 flex-1">{finding.title}</p>
                <Button onClick={() => setTab('inspector')}>Details</Button>
              </div>
            )}
          </div>
        </div>
        {wide && show('inspector') && (
          <Resizer
            side="right"
            label="Width of the inspector"
            range={INSPECTOR}
            width={width}
            onWidth={setWidth}
          />
        )}
        {show('inspector') && inspector && (
          <aside
            aria-label="Inspector"
            className="shrink-0 max-lg:w-full!"
            style={{ width: `min(${width}px, 42vw)` }}
          >
            {inspector}
          </aside>
        )}
      </div>
      {!wide && (
        <div role="group" aria-label="Panel" className="flex shrink-0 gap-1 p-2">
          {(
            [
              ['list', clean ? 'Result' : `Report, ${visible.length}`],
              ['canvas', 'Pages'],
              ['inspector', 'Inspector'],
            ] as const
          ).map(([value, label]) => (
            <button
              key={value}
              type="button"
              aria-pressed={tab === value}
              disabled={value === 'inspector' && !inspector}
              onClick={() => setTab(value)}
              className="h-10 flex-1 rounded-md font-medium text-muted disabled:opacity-45 aria-pressed:bg-fill aria-pressed:text-text"
            >
              {label}
            </button>
          ))}
        </div>
      )}
    </main>
  )
}
