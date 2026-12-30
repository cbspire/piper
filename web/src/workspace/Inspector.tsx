import { CircleCheck, CircleMinus, CircleX, TrendingDown, TrendingUp, X, type LucideIcon } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { api } from '../api/client'
import type {
  CombinedFix,
  Credentials,
  ElementRef,
  Finding,
  Fix as FixData,
  ImplementationNote,
  Region,
  Rule,
  StyleDiff,
  Unmatched,
  Verification,
} from '../api/types'
import { Button, CauseTag, CopyButton, CssValue, cx, IconButton, Notice, SeverityTag } from '../components/ui'
import { announce } from '../lib/announce'
import { CATEGORY_LABEL, formatInt, formatPercent, plural, px, shortStep } from '../lib/format'

function Section({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
  return (
    <section className="border-b px-3 py-2.5">
      <div className="mb-1 flex min-h-6 items-center justify-between gap-2">
        <h3 className="font-semibold">{title}</h3>
        {action && <div className="flex items-center gap-1">{action}</div>}
      </div>
      {children}
    </section>
  )
}

function Shell({
  title,
  meta,
  actions,
  onClose,
  children,
}: {
  title: string
  meta?: ReactNode
  actions?: ReactNode
  onClose: () => void
  children: ReactNode
}) {
  return (
    <div className="@container flex h-full min-h-0 flex-col">
      <div className="shrink-0 border-b px-3 py-2">
        <div className="flex items-start gap-2">
          <h2 className="min-w-0 flex-1 pt-0.5 text-lg leading-5 font-semibold break-words">{title}</h2>
          {actions}
          <IconButton
            icon={X}
            label="Close the inspector"
            hint="Esc"
            className="h-6! w-6!"
            onClick={onClose}
          />
        </div>
        {meta && <div className="mt-1.5 flex flex-wrap items-center gap-x-4 gap-y-1">{meta}</div>}
      </div>
      <div className="min-h-0 flex-1 overflow-auto">{children}</div>
    </div>
  )
}

export function FindingInspector({
  comparison,
  finding: f,
  regions,
  credentials,
  locked,
  onVerified,
  onClose,
}: {
  comparison: string
  finding: Finding
  regions: Region[]
  /** Of the target, when this session knows them. */
  credentials?: Credentials
  /** The whole report is being verified. */
  locked: boolean
  onVerified: (finding: string, verification: Verification) => void
  onClose: () => void
}) {
  const { cause } = f
  const occurrences = f.occurrences ?? []
  return (
    <Shell
      title={f.title}
      onClose={onClose}
      actions={<CopyButton text={JSON.stringify(f, null, 2)} label="Copy the finding as JSON" />}
      meta={
        <>
          <SeverityTag severity={f.severity} />
          <span>{CATEGORY_LABEL[f.category]}</span>
          <CauseTag status={cause.status} confidence={cause.confidence} />
        </>
      }
    >
      <Section title="Cause">
        <p className="break-words">{cause.summary}</p>
        {!!cause.evidence?.length && (
          <ul className="mt-1.5 list-disc space-y-0.5 pl-4 text-muted">
            {cause.evidence.map((line, i) => (
              <li key={i} className="break-words">
                <Clamped text={line} />
              </li>
            ))}
          </ul>
        )}
        {cause.selector && cause.selector !== f.target?.selector && (
          <p className="mt-1.5">
            Responsible element <Clamped text={cause.selector} className="font-mono text-sm" />
          </p>
        )}
      </Section>
      <Fix
        comparison={comparison}
        finding={f}
        credentials={credentials}
        locked={locked}
        onVerified={onVerified}
      />
      <Pixels regions={regions.filter((r) => f.regions.includes(r.id))} />
      {f.styles.length > 0 && (
        <Section title="Style differences">
          <Styles styles={f.styles} />
        </Section>
      )}
      {f.offset && (f.offset.x !== 0 || f.offset.y !== 0 || f.offset.w !== 0 || f.offset.h !== 0) && (
        <Section title="Position and size">
          <dl className="grid grid-cols-4 font-mono text-sm">
            {(['x', 'y', 'w', 'h'] as const).map((k) => (
              <div key={k}>
                <dt className="text-muted">{{ x: 'x', y: 'y', w: 'width', h: 'height' }[k]}</dt>
                <dd>{signed(f.offset?.[k] ?? 0)}</dd>
              </div>
            ))}
          </dl>
        </Section>
      )}
      <Rules title="Matched rules, target" rules={cause.rules} />
      <Rules title="Matched rules, reference" rules={cause.referenceRules} />
      <Element side="Reference" element={f.reference} />
      <Element side="Target" element={f.target} />
      {(occurrences.length > 0 || f.cascaded > 0) && (
        <Section title="Also affected">
          {f.cascaded > 0 && <p>{plural(f.cascaded, 'element')} moved only as a consequence.</p>}
          {occurrences.length > 0 && (
            <>
              <p>{plural(occurrences.length, 'other element')} with the same cause:</p>
              <ul className="mt-1 max-h-40 overflow-auto font-mono text-sm">
                {occurrences.map((o, i) => (
                  <li key={i} className="truncate">
                    {o.target?.selector ?? o.reference?.selector}
                  </li>
                ))}
              </ul>
            </>
          )}
        </Section>
      )}
      <p className="px-3 py-2.5 text-sm text-muted">
        {plural(f.changedPixels, 'changed pixel')}
        {f.reference && f.target && `, element match ${formatPercent(f.matchConfidence)}`}
      </p>
    </Shell>
  )
}

export function CombinedInspector({
  fix,
  findings,
  onSelect,
  onClose,
}: {
  fix: CombinedFix
  findings: Finding[]
  onSelect: (id: string) => void
  onClose: () => void
}) {
  return (
    <Shell title="Combined fix" onClose={onClose}>
      <Section title="Measured with all of them">
        <Counts before={fix.beforePixels} after={fix.afterPixels} label="changed pixels in the page" />
      </Section>
      <Section title="CSS" action={<CopyButton text={fix.css} label="Copy the combined CSS" />}>
        <Css text={fix.css} label="Combined CSS" />
      </Section>
      <Section title="Findings, in the order applied">
        <ol>
          {fix.findings.map((id) => (
            <li key={id}>
              <button type="button" onClick={() => onSelect(id)} className="py-0.5 text-left hover:underline">
                <span className="font-mono text-sm text-muted">{id.replace(/^f/, '')}</span>{' '}
                {findings.find((f) => f.id === id)?.title ?? id}
              </button>
            </li>
          ))}
        </ol>
      </Section>
    </Shell>
  )
}

export function UnmatchedInspector({ item, onClose }: { item: Unmatched; onClose: () => void }) {
  const side = item.side === 'reference' ? 'Reference' : 'Target'
  return (
    <Shell title={`Only in the ${item.side}`} onClose={onClose}>
      <Element side={side} element={item.element} />
    </Shell>
  )
}

export function NoteInspector({ note, onClose }: { note: ImplementationNote; onClose: () => void }) {
  return (
    <Shell title={note.summary} onClose={onClose} meta="Not visible in the pixels">
      {!!note.styles?.length && (
        <Section title="Style differences">
          <Styles styles={note.styles} />
        </Section>
      )}
      <Element side="Reference" element={note.reference} />
      <Element side="Target" element={note.target} />
    </Shell>
  )
}

const signed = (n: number) => (n > 0 ? `+${px(n)}` : px(n)).replace('-', '−')

const RESULT: Record<Verification['status'], { icon: LucideIcon; label: string }> = {
  resolved: { icon: CircleCheck, label: 'Resolved' },
  improved: { icon: TrendingDown, label: 'Improved' },
  unchanged: { icon: CircleMinus, label: 'No effect' },
  regressed: { icon: TrendingUp, label: 'Worse' },
  failed: { icon: CircleX, label: 'Failed' },
}

const More = ({ open, onToggle, label }: { open: boolean; onToggle: () => void; label: string }) => (
  <button
    type="button"
    aria-expanded={open}
    onClick={onToggle}
    className="ml-1 font-sans text-sm text-text underline"
  >
    {open ? 'Show less' : `Show ${label}`}
  </button>
)

/** About two lines of the inspector. */
const LONG = 120

/** Selectors can have hundreds of characters: a long one is cut to two lines until it is asked for. */
function Clamped({ text, className }: { text: string; className?: string }) {
  const [open, setOpen] = useState(false)
  if (text.length <= LONG) return <span className={cx('wrap-anywhere', className)}>{text}</span>
  return (
    <>
      <span className={cx('wrap-anywhere', !open && 'line-clamp-2', className)}>{text}</span>
      <More open={open} onToggle={() => setOpen(!open)} label="all" />
    </>
  )
}

function Counts({ before, after, label }: { before: number; after: number; label: string }) {
  return (
    <>
      <p className="font-mono text-[1.25rem]/6 font-semibold">
        <span className="sr-only">Changed pixels before: </span>
        {formatInt(before)}{' '}
        <span aria-hidden className="font-normal text-muted">
          →
        </span>{' '}
        <span className="sr-only">, after: </span>
        {formatInt(after)}
      </p>
      <p className="text-sm text-muted">{label}</p>
    </>
  )
}

const Css = ({ text, label }: { text: string; label: string }) => (
  <pre
    tabIndex={0}
    aria-label={label}
    className="max-h-96 overflow-auto border bg-surface px-2 py-1.5 font-mono text-sm wrap-anywhere whitespace-pre-wrap"
  >
    {text}
  </pre>
)

/** What the comparison measured on the regions: movement, and pictures that are only encoded differently. */
function Pixels({ regions }: { regions: Region[] }) {
  const measured = regions.filter((r) => r.shift ?? r.soft)
  if (!measured.length) return null
  return (
    <Section title="Measured on the pixels">
      <ul className="max-h-40 space-y-0.5 overflow-auto">
        {measured.map((r) => (
          <li key={r.id}>
            <span className="font-mono text-sm text-muted">{r.id}</span>{' '}
            {r.shift && (
              <>
                Moved <span className="font-mono text-sm">x {signed(r.shift.x)}</span>,{' '}
                <span className="font-mono text-sm">y {signed(r.shift.y)}</span> px;{' '}
                {formatPercent(r.shift.residual)} of the changed pixels stay after undoing it.{' '}
              </>
            )}
            {r.soft && 'Same picture, resampled or compressed differently.'}
          </li>
        ))}
      </ul>
    </Section>
  )
}

function Result({ value: v, edited }: { value: Verification; edited: boolean }) {
  const { icon: Icon, label } = RESULT[v.status]
  const bad = v.status === 'failed' || v.status === 'regressed'
  return (
    <div className="border border-control bg-surface">
      <p className={cx('flex items-center gap-1.5 border-b px-2 py-1 font-semibold', bad && 'text-accent')}>
        <Icon size={15} strokeWidth={2} aria-hidden />
        {label}
        {edited && <span className="ml-auto text-sm font-normal text-muted">other CSS</span>}
      </p>
      {v.status === 'failed' ? (
        <p className="px-2 py-1.5 break-words">{v.error || 'The fix could not be measured.'}</p>
      ) : (
        <div className="px-2 py-1.5">
          <Counts before={v.beforePixels} after={v.afterPixels} label="changed pixels in this area" />
          <p className="mt-1 text-sm">
            Page <span className="font-mono">{formatInt(v.pageBefore)}</span> →{' '}
            <span className="font-mono">{formatInt(v.pageAfter)}</span>
          </p>
          {!v.restored && (
            <p className="mt-1 text-sm">The page did not return to its original pixels afterwards.</p>
          )}
        </div>
      )}
    </div>
  )
}

function Fix({
  comparison,
  finding,
  credentials,
  locked,
  onVerified,
}: {
  comparison: string
  finding: Finding
  credentials?: Credentials
  locked: boolean
  onVerified: (finding: string, verification: Verification) => void
}) {
  const { fix } = finding
  const proposed = fix?.css ?? ''
  // Null until it is edited, so that it follows a report that is loaded again.
  const [draft, setCss] = useState<string | null>(null)
  const css = draft ?? proposed
  const [own, setOwn] = useState<Verification>()
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string>()
  const edited = css !== proposed
  const result = edited ? (own ?? fix?.verification) : (fix?.verification ?? own)

  const verify = async () => {
    setBusy(true)
    setError(undefined)
    announce('Verifying the fix.')
    try {
      const verification = await api.verify(comparison, finding.id, edited ? css : undefined, credentials)
      if (edited) setOwn(verification)
      else onVerified(finding.id, verification)
      announce(
        `${RESULT[verification.status].label}. ${formatInt(verification.beforePixels)} changed pixels before, ${formatInt(verification.afterPixels)} after.`,
      )
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  const alternatives = finding.alternatives ?? []
  return (
    <>
      <Section
        title={fix ? 'Proposed CSS' : 'Try CSS'}
        action={css && <CopyButton text={css} label="Copy the CSS" />}
      >
        <div
          className={cx('grid gap-2', 'grid-cols-[minmax(0,1fr)_minmax(0,11rem)] @max-[22rem]:grid-cols-1')}
        >
          <div>
            <textarea
              aria-label="CSS to verify"
              value={css}
              onChange={(e) => setCss(e.target.value)}
              spellCheck={false}
              autoCapitalize="off"
              rows={Math.min(14, Math.max(5, css.split('\n').length + 1))}
              placeholder={fix ? undefined : 'selector { property: value }'}
              className="block w-full resize-y border border-control bg-bg p-2 font-mono text-sm"
            />
          </div>
          <div aria-busy={busy}>
            {result ? (
              <div className={cx(busy && 'opacity-50')}>
                <Result value={result} edited={!!result.css && result.css.trim() !== css.trim()} />
              </div>
            ) : (
              <p className="border border-dashed border-control p-2 text-sm text-muted">
                Not verified. Piper can apply this CSS to a temporary copy of the target and count the changed
                pixels.
              </p>
            )}
          </div>
        </div>
        {fix?.scope && <Scope scope={fix.scope} />}
        {fix?.media && (
          <p className="mt-1.5 text-sm">
            Applies in <code className="font-mono">{fix.media}</code>
          </p>
        )}
        {fix?.note && <p className="mt-1.5 text-sm text-muted">{fix.note}</p>}
        {error && (
          <div className="mt-2">
            <Notice role="alert">{error}</Notice>
          </div>
        )}
        <div className="mt-2 flex gap-2">
          <Button
            kind={result && !edited ? 'plain' : 'primary'}
            disabled={busy || locked || !css.trim()}
            onClick={() => void verify()}
            className="min-w-24"
          >
            {busy ? 'Verifying…' : result ? 'Verify again' : 'Verify fix'}
          </Button>
          {edited && fix && <Button onClick={() => setCss(null)}>Reset</Button>}
        </div>
      </Section>
      {alternatives.length > 0 && (
        <Section title="Other candidate causes">
          <ul className="space-y-3">
            {alternatives.map((a, i) => (
              <Alternative key={i} fix={a} onUse={() => setCss(a.css)} />
            ))}
          </ul>
        </Section>
      )}
    </>
  )
}

function Scope({ scope: s }: { scope: NonNullable<FixData['scope']> }) {
  return (
    <p className="mt-1.5 text-sm">
      <span className="font-medium">{s.safe ? 'Safe scope.' : 'Scope not safe.'}</span> The selector matches{' '}
      {plural(s.matches, 'element')}, {formatInt(s.affected)} with this difference.{s.note && ` ${s.note}`}
    </p>
  )
}

function Alternative({ fix, onUse }: { fix: FixData; onUse: () => void }) {
  const v = fix.verification
  return (
    <li>
      <div className="mb-1 flex items-center justify-between gap-2">
        <p className="text-sm">
          {!v ? (
            <span className="text-muted">Not tried</span>
          ) : v.status === 'failed' ? (
            <>Failed: {v.error || 'it could not be measured.'}</>
          ) : (
            <>
              <span className="font-medium">{RESULT[v.status].label}</span>{' '}
              <span className="font-mono">
                {formatInt(v.beforePixels)} → {formatInt(v.afterPixels)}
              </span>{' '}
              changed pixels
            </>
          )}
        </p>
        <span className="flex items-center">
          <Button kind="quiet" onClick={onUse} className="h-6! px-1.5! text-sm">
            Edit above
          </Button>
          <CopyButton text={fix.css} label="Copy this CSS" />
        </span>
      </div>
      <Css text={fix.css} label="Alternative CSS" />
      {fix.scope && <Scope scope={fix.scope} />}
      {fix.note && <p className="mt-1 text-sm text-muted">{fix.note}</p>}
    </li>
  )
}

function Styles({ styles }: { styles: StyleDiff[] }) {
  const cell = 'border-b py-1 pr-2 text-left align-baseline font-normal'
  return (
    <table className="w-full table-fixed">
      <thead className="text-sm text-muted">
        <tr>
          <th scope="col" className={cx(cell, 'w-[34%]')}>
            Property
          </th>
          <th scope="col" className={cell}>
            Reference
          </th>
          <th scope="col" className={cell}>
            Target
          </th>
        </tr>
      </thead>
      <tbody>
        {styles.map((s) => (
          <tr key={s.property} className="last:[&>*]:border-b-0">
            <th scope="row" className={cx(cell, 'font-mono text-sm break-words')}>
              {s.property}
              {!s.visual && <span className="block font-sans text-xs text-muted">not visible</span>}
            </th>
            <td className={cell}>
              <CssValue value={s.reference} />
            </td>
            <td className={cell}>
              <CssValue value={s.target} />
            </td>
          </tr>
        ))}
      </tbody>
    </table>
  )
}

const fileName = (source: string) => source.split(/[?#]/)[0]?.split('/').filter(Boolean).at(-1) ?? source

function Rules({ title, rules }: { title: string; rules?: Rule[] | null }) {
  if (!rules?.length) return null
  return (
    <Section title={title}>
      <ul className="space-y-2">
        {rules.map((r, i) => (
          <li key={i} className="font-mono text-sm">
            <div className="flex items-baseline justify-between gap-3">
              <div className="min-w-0">
                <Clamped text={r.selector} />
              </div>
              {r.source && (
                <span className="max-w-[45%] shrink-0 truncate text-muted" title={r.source}>
                  {fileName(r.source)}
                  {r.line ? `:${r.line}` : ''}
                </span>
              )}
            </div>
            <div className={cx('pl-4 break-words', !r.active && 'text-muted')}>
              <span className={cx(!r.active && 'line-through')}>
                {r.property}: <CssValue value={r.value} />
                {r.important && ' !important'}
              </span>
              {!r.active && <span className="font-sans"> overridden</span>}
            </div>
            {r.resolved && r.resolved !== r.value && (
              <div className="pl-4 text-muted">
                = <CssValue value={r.resolved} />
              </div>
            )}
            {r.media && <div className="pl-4 text-muted">@media {r.media.replace(/^@media\s*/, '')}</div>}
            {r.inherited && <div className="pl-4 text-muted">inherited from {r.inherited}</div>}
          </li>
        ))}
      </ul>
    </Section>
  )
}

function Breadcrumb({ steps }: { steps: string[] }) {
  const [full, setFull] = useState(false)
  const all = steps.join(' › ')
  const short = steps.map(shortStep).join(' › ')
  return (
    <p className="mt-0.5 text-sm wrap-anywhere text-muted">
      {full ? all : short}
      {all !== short && <More open={full} onToggle={() => setFull(!full)} label="full path" />}
    </p>
  )
}

function Element({ side, element: e }: { side: 'Reference' | 'Target'; element?: ElementRef }) {
  if (!e)
    return (
      <Section title={`${side} element`}>
        <p className="text-muted">None.</p>
      </Section>
    )
  return (
    <Section
      title={`${side} element`}
      action={<CopyButton text={e.selector} label={`Copy the ${side.toLowerCase()} selector`} />}
    >
      <div className="font-mono text-sm">
        <Clamped text={e.selector} />
      </div>
      {!!e.breadcrumb?.length && <Breadcrumb steps={e.breadcrumb} />}
      <p className="mt-0.5 font-mono text-sm text-muted">
        {px(e.rect.w)} × {px(e.rect.h)} at {px(e.rect.x)}, {px(e.rect.y)}
      </p>
      {e.html && (
        <div className="relative mt-1.5 border bg-surface">
          <pre
            tabIndex={0}
            aria-label={`${side} HTML`}
            className="max-h-36 overflow-auto py-1.5 pr-8 pl-2 font-mono text-sm wrap-anywhere whitespace-pre-wrap"
          >
            {e.html}
          </pre>
          <CopyButton
            text={e.html}
            label={`Copy the ${side.toLowerCase()} HTML`}
            className="absolute top-0.5 right-0.5 bg-surface"
          />
        </div>
      )}
    </Section>
  )
}
