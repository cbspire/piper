import {
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Download,
  FlaskConical,
  Minus,
  Pencil,
  Plus,
  RotateCw,
  Square,
  SquareDashed,
  SquareDot,
} from 'lucide-react'
import { useEffect, useId, useRef, useState } from 'react'
import { artifactUrl, exportUrl } from '../api/client'
import type { ArtifactName, ComparisonRecord } from '../api/types'
import { Button, cx, IconButton, Select } from '../components/ui'
import { viewportName } from '../lib/format'
import { navigate } from '../lib/router'
import { VIEWS, type ViewMode } from './geometry'
import { BOX_LABEL, type BoxMode } from './labels'
import { useZoomLabel, type ZoomStore } from './zoomStore'

const BOX_ICON = { all: Square, selected: SquareDot, none: SquareDashed }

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
  onBoxes: () => void
  onRerun: () => void
  /** Whether any finding has a fix to try. */
  verifiable: boolean
  verifying: boolean
  onVerify: () => void
  onCancelVerify: () => void
  onEdit: () => void
  busy: boolean
}

const Divider = ({ className }: { className?: string }) => (
  <span aria-hidden className={cx('mx-1 h-4 w-px shrink-0 bg-line', className)} />
)

export function Toolbar(props: Props) {
  const { record, group, view, onView, zoom, position, total, onStep, boxes } = props
  return (
    <div
      role="group"
      aria-label="Comparison tools"
      className="flex h-10 shrink-0 items-center gap-0.5 overflow-x-auto border-b px-2 max-sm:h-auto max-sm:flex-wrap max-sm:gap-y-1 max-sm:py-1"
    >
      <div role="group" aria-label="View" className="flex max-xl:hidden">
        {VIEWS.map((v, i) => (
          <button
            key={v.value}
            type="button"
            aria-pressed={view === v.value}
            title={`${v.label} (${i + 1})`}
            onClick={() => onView(v.value)}
            className={cx(
              'relative -ml-px h-7 border border-control px-2.5 whitespace-nowrap first:ml-0 focus-visible:z-10',
              view === v.value ? 'bg-text text-bg' : 'hover:bg-hover',
            )}
          >
            {v.label}
          </button>
        ))}
      </div>
      <Select
        aria-label="View"
        value={view}
        onChange={(e) => onView(e.target.value as ViewMode)}
        className="w-28! shrink-0 xl:hidden"
      >
        {VIEWS.map((v) => (
          <option key={v.value} value={v.value}>
            {v.label}
          </option>
        ))}
      </Select>
      <Divider />
      <Zoom store={zoom} />
      <Divider className="max-sm:hidden" />
      <div className="flex items-center">
        <IconButton
          icon={ChevronLeft}
          label="Previous difference"
          hint="p"
          disabled={!total}
          onClick={() => onStep(-1)}
        />
        <span className="min-w-14 text-center font-mono text-sm whitespace-nowrap">
          {position || '–'} / {total}
        </span>
        <IconButton
          icon={ChevronRight}
          label="Next difference"
          hint="n"
          disabled={!total}
          onClick={() => onStep(1)}
        />
        <IconButton
          icon={BOX_ICON[boxes]}
          label={BOX_LABEL[boxes]}
          hint="b"
          onClick={props.onBoxes}
          className={cx(boxes !== 'none' && 'bg-hover')}
        />
      </div>
      {group.length > 1 && (
        <>
          <Divider className="max-sm:hidden" />
          <nav aria-label="Viewports" className="flex">
            {group.map((r) => (
              <button
                key={r.id}
                type="button"
                aria-current={r.id === record.id ? 'page' : undefined}
                onClick={() => navigate(`/c/${encodeURIComponent(r.id)}?view=${view}`)}
                className={cx(
                  'relative h-7 px-2 whitespace-nowrap',
                  r.id === record.id
                    ? 'font-medium after:absolute after:inset-x-2 after:bottom-0 after:h-0.5 after:bg-accent'
                    : 'text-muted hover:bg-hover',
                )}
              >
                {viewportName(r.viewport)}
                {r.status !== 'done' && <span className="ml-1 text-sm text-muted">{r.status}</span>}
              </button>
            ))}
          </nav>
        </>
      )}
      <span className="flex-1" />
      {props.verifying ? (
        <span className="flex items-center gap-1.5 whitespace-nowrap">
          <Elapsed />
          <Button disabled={props.busy} onClick={props.onCancelVerify} aria-label="Cancel the verification">
            Cancel
          </Button>
        </span>
      ) : (
        props.verifiable && (
          <Button
            kind="quiet"
            disabled={props.busy}
            onClick={props.onVerify}
            title="Try the proposed CSS on the target and count the changed pixels"
            className="max-sm:px-1.5!"
          >
            <FlaskConical size={14} strokeWidth={1.75} aria-hidden />
            <span className="max-sm:sr-only">Verify fixes</span>
          </Button>
        )
      )}
      <IconButton icon={Pencil} label="Edit and run again" onClick={props.onEdit} />
      <Button kind="quiet" onClick={props.onRerun} disabled={props.busy} className="max-sm:px-1.5!">
        <RotateCw size={14} strokeWidth={1.75} aria-hidden />
        <span className="max-sm:sr-only">Rerun</span>
      </Button>
      <Export id={record.id} />
    </div>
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
    <span className="flex items-center gap-1.5">
      <span aria-hidden className="running size-1.5 bg-accent" />
      Verifying fixes <span className="min-w-9 font-mono text-sm text-muted">{seconds} s</span>
    </span>
  )
}

function Zoom({ store }: { store: ZoomStore }) {
  const { percent, fit } = useZoomLabel(store)
  return (
    <div role="group" aria-label="Zoom" className="flex items-center">
      <IconButton icon={Minus} label="Zoom out" hint="-" onClick={() => store.step(-1)} />
      <button
        type="button"
        title="Zoom to 100% (0)"
        aria-label={`Zoom ${percent}. Set to 100%`}
        onClick={() => store.to(1)}
        className="h-7 w-12 text-center font-mono text-sm hover:bg-hover"
      >
        {percent}
      </button>
      <IconButton icon={Plus} label="Zoom in" hint="+" onClick={() => store.step(1)} />
      <Button
        kind="quiet"
        aria-pressed={fit}
        title="Fit to width (f)"
        onClick={() => store.toFit()}
        className={cx('px-2!', fit && 'bg-hover')}
      >
        Fit
      </Button>
    </div>
  )
}

const IMAGES: [ArtifactName, string][] = [
  ['reference.png', 'Reference PNG'],
  ['target.png', 'Target PNG'],
  ['diff.png', 'Difference PNG'],
  ['heatmap.png', 'Heatmap PNG'],
  ['mask.png', 'Mask PNG'],
]

function Export({ id }: { id: string }) {
  const menu = useRef<HTMLDivElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)
  const menuId = useId()
  const row = 'block px-3 py-1 hover:bg-hover focus-visible:-outline-offset-2'
  const close = () => menu.current?.hidePopover()
  /** Browsers without anchor positioning would centre the popover. */
  const place = () => {
    if (!menu.current || !trigger.current || CSS.supports('position-area: block-end')) return
    const box = trigger.current.getBoundingClientRect()
    menu.current.style.top = `${box.bottom + scrollY}px`
    menu.current.style.right = `${document.documentElement.clientWidth - box.right}px`
  }
  return (
    <>
      <Button ref={trigger} popoverTarget={menuId} className="ml-1 max-sm:ml-0 max-sm:px-1.5!">
        <Download size={14} strokeWidth={1.75} aria-hidden />
        <span className="max-sm:sr-only">Export</span>
        <ChevronDown size={12} aria-hidden className="max-sm:hidden" />
      </Button>
      <div ref={menu} id={menuId} popover="auto" className="menu w-48 py-1" onToggle={place}>
        <ul onClick={close}>
          <li>
            <a className={row} href={exportUrl(id, 'json')} download>
              Report JSON
            </a>
          </li>
          <li>
            <a className={row} href={exportUrl(id, 'html')} download>
              Report HTML
            </a>
          </li>
          <li className="mb-1 border-b pb-1">
            <a className={row} href={exportUrl(id, 'markdown')} download>
              Report Markdown
            </a>
          </li>
          {IMAGES.map(([name, label]) => (
            <li key={name}>
              <a className={row} href={artifactUrl(id, name)} download={name}>
                {label}
              </a>
            </li>
          ))}
        </ul>
      </div>
    </>
  )
}
