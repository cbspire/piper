import {
  ChevronLeft,
  ChevronRight,
  CircleQuestionMark,
  Command,
  Download,
  Ellipsis,
  FlaskConical,
  Maximize,
  Minimize,
  Minus,
  PanelLeft,
  PanelRight,
  Pencil,
  Plus,
  RotateCw,
  Rows3,
  SunMoon,
} from 'lucide-react'
import { useEffect, useState } from 'react'
import type { ComparisonRecord } from '../api/types'
import { ThemeItems, Wordmark } from '../components/Header'
import { IconButton } from '../components/marks'
import { MOD } from '../components/Palette'
import { Button } from '../components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '../components/ui/dropdown-menu'
import { NativeSelect } from '../components/ui/field'
import { Segmented } from '../components/ui/toggle-group'
import { cn } from '../lib/cn'
import { shortUrl, viewportName, viewportSize } from '../lib/format'
import { navigate } from '../lib/router'
import { BOX_ICON, imageFiles, reportFiles } from './actions'
import { VIEWS, type ViewMode } from './geometry'
import { BOX_MODES, BOX_NAME, type BoxMode } from './labels'
import { useZoomLabel, type ZoomStore } from './zoomStore'

interface Props {
  record: ComparisonRecord
  group: ComparisonRecord[]
  view: ViewMode
  onView: (view: ViewMode) => void
  zoom: ZoomStore
  /** 1-based position of the selection in the visible list, 0 for none. */
  position: number
  total: number
  onStep: (direction: 1 | -1) => void
  boxes: BoxMode
  onBoxes: (mode: BoxMode) => void
  onRerun: () => void
  /** Whether any finding has a fix to try. */
  verifiable: boolean
  verifying: boolean
  onVerify: () => void
  onCancelVerify: () => void
  onEdit: () => void
  busy: boolean
  /** Absent on a small screen, where the panels are tabs. */
  panels?: {
    list: boolean
    onList: () => void
    inspector: boolean
    onInspector: () => void
    /** Something is selected, so there is an inspector. */
    inspectable: boolean
    focus: boolean
    onFocus: () => void
  }
  onRaw: () => void
  onPalette: () => void
  onHelp: () => void
}

export function Toolbar(props: Props) {
  const { record, group, view, onView, zoom, position, total, onStep, panels } = props
  return (
    <header
      role="group"
      aria-label="Comparison tools"
      className="flex shrink-0 flex-wrap items-center gap-x-3 gap-y-1 px-2 max-sm:gap-x-1 py-2 sm:h-12 sm:flex-nowrap sm:py-0"
    >
      <div className="flex min-w-0 flex-1 items-center gap-2 max-sm:basis-[calc(100%-3rem)]">
        <Wordmark />
        {panels && (
          <IconButton
            icon={PanelLeft}
            label={panels.list ? 'Hide the list' : 'Show the list'}
            hint="l"
            onClick={panels.onList}
            className="text-muted"
          />
        )}
        <h1
          title={`${record.reference}\n${record.target}`}
          className="flex min-w-0 items-baseline gap-1.5 text-base font-medium"
        >
          <span className="truncate">{shortUrl(record.reference)}</span>
          <span className="shrink-0 font-normal text-muted">to</span>
          <span className="truncate">{shortUrl(record.target)}</span>
        </h1>
      </div>

      {group.length > 1 ? (
        <nav
          aria-label="Viewports"
          className="flex shrink-0 overflow-x-auto rounded-md bg-fill p-0.5 max-sm:order-3"
        >
          {group.map((r) => (
            <button
              key={r.id}
              type="button"
              aria-current={r.id === record.id ? 'page' : undefined}
              title={viewportSize(r.viewport)}
              onClick={() => navigate(`/c/${encodeURIComponent(r.id)}?view=${view}`)}
              className="h-6 rounded-sm px-2.5 font-medium whitespace-nowrap text-muted hover:text-text aria-[current]:bg-raised aria-[current]:text-text aria-[current]:shadow-key"
            >
              {viewportName(r.viewport)}
              {r.status !== 'done' && <span className="ml-1 font-normal">{r.status}</span>}
            </button>
          ))}
        </nav>
      ) : null}

      <Segmented
        label="View"
        className="shrink-0 max-xl:hidden"
        value={view}
        onChange={onView}
        options={VIEWS.map((v, i) => ({ ...v, title: `${v.label} (${i + 1})` }))}
      />
      <NativeSelect
        aria-label="View"
        value={view}
        onChange={(e) => onView(e.target.value as ViewMode)}
        className="w-32 shrink-0 max-sm:order-4 max-sm:mr-auto max-sm:w-27 xl:hidden [&>select]:h-7"
      >
        {VIEWS.map((v) => (
          <option key={v.value} value={v.value}>
            {v.label}
          </option>
        ))}
      </NativeSelect>

      <Zoom store={zoom} />

      <div role="group" aria-label="Differences" className="flex shrink-0 items-center max-sm:order-5">
        <IconButton
          icon={ChevronLeft}
          label="Previous difference"
          hint="p"
          disabled={!total}
          onClick={() => onStep(-1)}
        />
        <span className="min-w-13 text-center max-sm:min-w-11 whitespace-nowrap text-muted">
          {position > 0 ? <span className="text-text">{position}</span> : '–'} / {total}
        </span>
        <IconButton
          icon={ChevronRight}
          label="Next difference"
          hint="n"
          disabled={!total}
          onClick={() => onStep(1)}
        />
      </div>

      {(props.verifying || (props.verifiable && panels)) && (
        <div className="flex shrink-0 max-sm:order-7">
          {props.verifying ? (
            <span className="flex h-7 items-center gap-2 rounded-md bg-fill pr-0.5 pl-2.5 whitespace-nowrap">
              <Elapsed />
              <Button
                variant="ghost"
                size="sm"
                disabled={props.busy}
                onClick={props.onCancelVerify}
                aria-label="Cancel the verification"
              >
                Cancel
              </Button>
            </span>
          ) : (
            <Button
              disabled={props.busy}
              onClick={props.onVerify}
              title="Try the proposed CSS on a temporary copy of the target and count the changed pixels"
            >
              <FlaskConical size={14} strokeWidth={1.75} aria-hidden />
              Verify fixes
            </Button>
          )}
        </div>
      )}

      <div className="flex shrink-0 items-center gap-0.5 max-sm:order-2 max-sm:ml-auto">
        <More {...props} />
        {panels && (
          <IconButton
            icon={PanelRight}
            label={panels.inspector ? 'Hide the inspector' : 'Show the inspector'}
            hint="i"
            disabled={!panels.inspectable}
            onClick={panels.onInspector}
            className="text-muted"
          />
        )}
      </div>
    </header>
  )
}

function More(props: Props) {
  const { record, boxes, panels } = props
  const BoxIcon = BOX_ICON[boxes]
  const icon = { size: 15, strokeWidth: 1.75, 'aria-hidden': true } as const
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon" aria-label="More" title="More">
          <Ellipsis {...icon} />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-60">
        <DropdownMenuSub>
          <DropdownMenuSubTrigger>
            <BoxIcon {...icon} />
            Boxes
            <span className="ml-auto text-sm text-muted">{BOX_NAME[boxes]}</span>
          </DropdownMenuSubTrigger>
          <DropdownMenuSubContent>
            <DropdownMenuRadioGroup value={boxes} onValueChange={(v) => props.onBoxes(v as BoxMode)}>
              {BOX_MODES.map((mode) => (
                <DropdownMenuRadioItem key={mode} value={mode}>
                  {BOX_NAME[mode]}
                </DropdownMenuRadioItem>
              ))}
            </DropdownMenuRadioGroup>
          </DropdownMenuSubContent>
        </DropdownMenuSub>
        <DropdownMenuItem onSelect={props.onRaw}>
          <Rows3 {...icon} />
          Raw pixel data
        </DropdownMenuItem>
        {panels && (
          <DropdownMenuItem onSelect={panels.onFocus}>
            {panels.focus ? <Minimize {...icon} /> : <Maximize {...icon} />}
            {panels.focus ? 'Leave focus mode' : 'Focus on the pages'}
            <DropdownMenuShortcut>.</DropdownMenuShortcut>
          </DropdownMenuItem>
        )}
        <DropdownMenuSeparator />
        {!panels && (
          <DropdownMenuItem
            onSelect={props.onVerify}
            disabled={props.busy || props.verifying || !props.verifiable}
          >
            <FlaskConical {...icon} />
            Verify fixes
          </DropdownMenuItem>
        )}
        <DropdownMenuItem onSelect={props.onRerun} disabled={props.busy}>
          <RotateCw {...icon} />
          Run again
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={props.onEdit}>
          <Pencil {...icon} />
          Edit and run again
        </DropdownMenuItem>
        <DropdownMenuSub>
          <DropdownMenuSubTrigger>
            <Download {...icon} />
            Export
          </DropdownMenuSubTrigger>
          <DropdownMenuSubContent>
            {[reportFiles(record.id), imageFiles(record.id)].map((files, i) => (
              <div key={i} role="group" aria-label={i ? 'Images' : 'Reports'}>
                {i > 0 && <DropdownMenuSeparator />}
                {files.map((f) => (
                  <DropdownMenuItem key={f.label} asChild>
                    <a href={f.url} download={f.name || true}>
                      {f.label}
                    </a>
                  </DropdownMenuItem>
                ))}
              </div>
            ))}
          </DropdownMenuSubContent>
        </DropdownMenuSub>
        <DropdownMenuSeparator />
        <DropdownMenuSub>
          <DropdownMenuSubTrigger>
            <SunMoon {...icon} />
            Theme
          </DropdownMenuSubTrigger>
          <DropdownMenuSubContent className="min-w-36">
            <ThemeItems />
          </DropdownMenuSubContent>
        </DropdownMenuSub>
        <DropdownMenuItem onSelect={props.onPalette}>
          <Command {...icon} />
          Commands
          <DropdownMenuShortcut>{MOD}K</DropdownMenuShortcut>
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={props.onHelp}>
          <CircleQuestionMark {...icon} />
          Keyboard shortcuts
          <DropdownMenuShortcut>?</DropdownMenuShortcut>
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function Elapsed() {
  const [seconds, setSeconds] = useState(0)
  useEffect(() => {
    const start = Date.now()
    const timer = window.setInterval(() => setSeconds(Math.floor((Date.now() - start) / 1000)), 1000)
    return () => window.clearInterval(timer)
  }, [])
  return (
    <>
      <span aria-hidden className="running size-1.5 bg-brand" />
      Verifying fixes
      <span className="min-w-7 text-right text-muted">{seconds} s</span>
    </>
  )
}

function Zoom({ store }: { store: ZoomStore }) {
  const { percent, fit } = useZoomLabel(store)
  return (
    <div role="group" aria-label="Zoom" className="flex shrink-0 items-center max-sm:order-6">
      <IconButton icon={Minus} label="Zoom out" hint="-" onClick={() => store.step(-1)} />
      <Button
        variant="ghost"
        title={percent === '100%' ? 'Fit to width (f)' : 'Zoom to 100% (0)'}
        aria-label={`Zoom ${percent}. ${percent === '100%' ? 'Fit to width' : 'Set to 100%'}`}
        onClick={() => (percent === '100%' ? store.toFit() : store.to(1))}
        className="w-11 px-0 font-normal"
      >
        {percent}
      </Button>
      <IconButton icon={Plus} label="Zoom in" hint="+" onClick={() => store.step(1)} />
      <Button
        variant="ghost"
        aria-pressed={fit}
        title="Fit to width (f)"
        onClick={() => store.toFit()}
        className={cn('px-2 max-sm:hidden', fit ? 'bg-fill' : 'text-muted')}
      >
        Fit
      </Button>
    </div>
  )
}
