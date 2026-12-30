import {
  ChevronRight,
  CircleCheck,
  CircleMinus,
  CircleX,
  ShieldAlert,
  ShieldCheck,
  TrendingDown,
  TrendingUp,
  X,
  type LucideIcon,
} from 'lucide-react'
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
import { CodeBlock, CodeEditor } from '../components/Code'
import { CauseTag, CopyButton, CssValue, IconButton, SeverityTag, TextLink } from '../components/marks'
import { Alert } from '../components/ui/alert'
import { Button } from '../components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '../components/ui/collapsible'
import { announce } from '../lib/announce'
import { cn } from '../lib/cn'
import {
  CATEGORY_LABEL,
  formatChange,
  formatInt,
  formatPercent,
  plural,
  px,
  shortSelector,
  shortStep,
} from '../lib/format'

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
    <div className="flex h-full min-h-0 flex-col">
      <div className="flex h-9 shrink-0 items-center gap-0.5 pr-2 pl-3">
        <div className="flex min-w-0 flex-1 items-center gap-x-3 text-muted">{meta}</div>
        {actions}
        <IconButton icon={X} size="icon-sm" label="Close the inspector" hint="Esc" onClick={onClose} />
      </div>
      <div className="min-h-0 flex-1 overflow-auto px-3 pt-1 pb-6">
        <h2 className="text-lg font-semibold wrap-break-word">{title}</h2>
        {children}
      </div>
    </div>
  )
}

function Section({ title, action, children }: { title: string; action?: ReactNode; children: ReactNode }) {
  return (
    <section className="mt-5">
      <div className="mb-1.5 flex min-h-7 items-center justify-between gap-2">
        <h3 className="font-semibold">{title}</h3>
        {action}
      </div>
      {children}
    </section>
  )
}

// What was opened stays open from one finding to the next.
const opened = new Map<string, boolean>()

/** Technical detail, closed until it is asked for. */
function Details({
  title,
  count,
  initial = false,
  children,
}: {
  title: string
  count?: number
  initial?: boolean
  children: ReactNode
}) {
  const [open, setOpen] = useState(opened.get(title) ?? initial)
  return (
    <Collapsible
      open={open}
      onOpenChange={(next) => {
        opened.set(title, next)
        setOpen(next)
      }}
    >
      <h3>
        <CollapsibleTrigger className="-mx-2 flex h-8 w-[calc(100%+1rem)] items-center gap-1.5 rounded-md px-2 text-left font-medium hover:bg-fill">
          <ChevronRight
            size={14}
            aria-hidden
            data-chevron
            className={cn('shrink-0 text-muted', open && 'rotate-90')}
          />
          {title}
          {count !== undefined && <span className="font-normal text-muted">{formatInt(count)}</span>}
        </CollapsibleTrigger>
      </h3>
      <CollapsibleContent className="pt-1 pb-4 pl-5">{children}</CollapsibleContent>
    </Collapsible>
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
  const evidence = cause.evidence ?? []
  const rules = (cause.rules?.length ?? 0) + (cause.referenceRules?.length ?? 0)
  const own = regions.filter((r) => f.regions.includes(r.id))
  const main = f.target ?? f.reference
  const { offset } = f
  const moved = offset && (offset.x !== 0 || offset.y !== 0 || offset.w !== 0 || offset.h !== 0)
  // An edited or alternative CSS lives here, because the alternatives are far below the editor.
  const [draft, setDraft] = useState<string | null>(null)
  return (
    <Shell
      title={f.title}
      onClose={onClose}
      actions={<CopyButton text={JSON.stringify(f, null, 2)} label="Copy the finding as JSON" />}
      meta={
        <>
          <SeverityTag severity={f.severity} />
          <span>{CATEGORY_LABEL[f.category]}</span>
        </>
      }
    >
      <p className="mt-2 text-pretty wrap-break-word">{cause.summary}</p>
      <div className="mt-2 flex items-center gap-3">
        <span className="shrink-0">
          <CauseTag status={cause.status} confidence={cause.confidence} />
        </span>
        {main && (
          <span className="flex min-w-0 items-center gap-0.5">
            <code title={main.selector} className="truncate font-mono text-sm text-muted">
              {shortSelector(main.selector)}
            </code>
            <CopyButton
              text={main.selector}
              label={`Copy the ${f.target ? 'target' : 'reference'} selector`}
              className="shrink-0"
            />
          </span>
        )}
      </div>

      <Fix
        comparison={comparison}
        finding={f}
        draft={draft}
        onDraft={setDraft}
        credentials={credentials}
        locked={locked}
        onVerified={onVerified}
      />

      <div className="mt-6">
        {(evidence.length > 0 || cause.selector) && (
          <Details title="Evidence" count={evidence.length || undefined}>
            <ul className="space-y-1.5">
              {evidence.map((line, i) => (
                <li key={i}>
                  <Clamped text={line} />
                </li>
              ))}
            </ul>
            {cause.selector && cause.selector !== f.target?.selector && (
              <p className="mt-2">
                Responsible element <Clamped text={cause.selector} className="font-mono text-sm" />
              </p>
            )}
          </Details>
        )}
        {(f.styles.length > 0 || moved) && (
          <Details title="Style differences" count={f.styles.length} initial={f.styles.length <= 4}>
            {f.styles.length > 0 && <Styles styles={f.styles} />}
            {moved && (
              <dl
                className="mt-2 grid grid-cols-4 gap-2"
                aria-label="Position and size, target minus reference"
              >
                {(['x', 'y', 'w', 'h'] as const).map((k) => (
                  <div key={k}>
                    <dt className="text-sm text-muted">{{ x: 'x', y: 'y', w: 'width', h: 'height' }[k]}</dt>
                    <dd>{signed(offset[k])}</dd>
                  </div>
                ))}
              </dl>
            )}
          </Details>
        )}
        {rules > 0 && (
          <Details title="Matched rules" count={rules}>
            <Rules title="Target" rules={cause.rules} />
            <Rules title="Reference" rules={cause.referenceRules} />
          </Details>
        )}
        <Details title="Elements">
          <div className="space-y-5">
            <Element side="Reference" element={f.reference} />
            <Element side="Target" element={f.target} />
          </div>
        </Details>
        {!!f.alternatives?.length && (
          <Details title="Other candidate causes" count={f.alternatives.length}>
            <ul className="space-y-4">
              {f.alternatives.map((a, i) => (
                <Alternative key={i} fix={a} onUse={() => setDraft(a.css)} />
              ))}
            </ul>
          </Details>
        )}
        {(occurrences.length > 0 || f.cascaded > 0) && (
          <Details title="Also affected" count={occurrences.length + f.cascaded}>
            {f.cascaded > 0 && <p>{plural(f.cascaded, 'element')} moved only as a consequence.</p>}
            {occurrences.length > 0 && (
              <>
                <p>{plural(occurrences.length, 'other element')} with the same cause:</p>
                <ul className="mt-1 max-h-48 space-y-0.5 overflow-auto font-mono text-sm text-muted">
                  {occurrences.map((o, i) => {
                    const selector = o.target?.selector ?? o.reference?.selector ?? ''
                    return (
                      <li key={i} title={selector} className="truncate">
                        {selector}
                      </li>
                    )
                  })}
                </ul>
              </>
            )}
          </Details>
        )}
        {own.length > 0 && (
          <Details title="Pixel regions" count={own.length}>
            <Pixels regions={own} />
          </Details>
        )}
        <p className="mt-3 text-sm text-muted">
          {plural(f.changedPixels, 'changed pixel')}
          {f.reference && f.target && `, element match ${formatPercent(f.matchConfidence)}`}
        </p>
      </div>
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
    <Shell title="Combined fix" onClose={onClose} meta="Every fix that helped, applied together">
      <Section title="CSS">
        <CodeBlock
          css={fix.css}
          label="Combined CSS"
          action={<CopyButton text={fix.css} label="Copy the combined CSS" />}
        />
      </Section>
      <Section title="Measured">
        <div className="rounded-lg bg-good-fill px-3 py-2.5">
          <Counts before={fix.beforePixels} after={fix.afterPixels} label="changed pixels in the page" />
        </div>
      </Section>
      <Section title="Findings, in the order applied">
        <ol className="-mx-2">
          {fix.findings.map((id) => (
            <li key={id}>
              <button
                type="button"
                onClick={() => onSelect(id)}
                className="flex w-full gap-2 rounded-md px-2 py-1.5 text-left hover:bg-fill"
              >
                <span className="min-w-5 text-right text-muted">{id.replace(/^f/, '')}</span>{' '}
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
  return (
    <Shell title={`Only in the ${item.side}`} onClose={onClose} meta="Unmatched element">
      <div className="mt-5">
        <Element side={item.side === 'reference' ? 'Reference' : 'Target'} element={item.element} />
      </div>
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
      <div className="mt-5 space-y-5">
        <Element side="Reference" element={note.reference} />
        <Element side="Target" element={note.target} />
      </div>
    </Shell>
  )
}

const signed = (n: number) => (n > 0 ? `+${px(n)}` : px(n)).replace('-', '−')

type Tone = 'good' | 'warn' | 'none'
const RESULT: Record<Verification['status'], { icon: LucideIcon; label: string; tone: Tone }> = {
  resolved: { icon: CircleCheck, label: 'Resolved', tone: 'good' },
  improved: { icon: TrendingDown, label: 'Improved', tone: 'good' },
  unchanged: { icon: CircleMinus, label: 'No effect', tone: 'none' },
  regressed: { icon: TrendingUp, label: 'Worse', tone: 'warn' },
  failed: { icon: CircleX, label: 'Failed', tone: 'warn' },
}
const FILL: Record<Tone, string> = { good: 'bg-good-fill', warn: 'bg-warn-fill', none: 'bg-fill' }
const INK: Record<Tone, string> = { good: 'text-good', warn: 'text-warn', none: 'text-text' }

/** About two lines of the inspector. */
const LONG = 120

/** Selectors can have hundreds of characters: a long one is cut to two lines until it is asked for. */
function Clamped({ text, className }: { text: string; className?: string }) {
  const [open, setOpen] = useState(false)
  if (text.length <= LONG) return <span className={cn('wrap-anywhere', className)}>{text}</span>
  return (
    <>
      <span className={cn('wrap-anywhere', !open && 'line-clamp-2', className)}>{text}</span>{' '}
      <TextLink onClick={() => setOpen(!open)}>{open ? 'Show less' : 'Show all'}</TextLink>
    </>
  )
}

function Counts({ before, after, label }: { before: number; after: number; label: string }) {
  return (
    <>
      <p className="flex flex-wrap items-baseline justify-between gap-x-3">
        <span className="text-figure font-semibold tracking-[-0.01em]">
          <span className="sr-only">Changed pixels before: </span>
          {formatInt(before)}{' '}
          <span aria-hidden className="font-normal text-muted">
            →
          </span>{' '}
          <span className="sr-only">, after: </span>
          {formatInt(after)}
        </span>
        <span className="text-lg font-semibold">{formatChange(before, after)}</span>
      </p>
      <p className="text-muted">{label}</p>
    </>
  )
}

function Result({ value: v, edited }: { value: Verification; edited: boolean }) {
  const { icon: Icon, label, tone } = RESULT[v.status]
  return (
    <div className={cn('rounded-lg px-3 py-2.5', FILL[tone])}>
      <p className={cn('flex items-center gap-1.5 font-semibold', INK[tone])}>
        <Icon size={15} strokeWidth={2} aria-hidden />
        {label}
        {edited && <span className="ml-auto font-normal text-muted">of other CSS</span>}
      </p>
      {v.status === 'failed' ? (
        <p className="mt-1 wrap-anywhere">{v.error || 'The fix could not be measured.'}</p>
      ) : (
        <div className="mt-1.5">
          <Counts before={v.beforePixels} after={v.afterPixels} label="changed pixels in this area" />
          <p className="mt-2 flex flex-wrap justify-between gap-x-3">
            <span>
              Page {formatInt(v.pageBefore)} → {formatInt(v.pageAfter)}
            </span>
            <span>{formatChange(v.pageBefore, v.pageAfter)}</span>
          </p>
          {!v.restored && (
            <p className="mt-1.5">The page did not return to its original pixels afterwards.</p>
          )}
        </div>
      )}
    </div>
  )
}

function Fix({
  comparison,
  finding,
  draft,
  onDraft,
  credentials,
  locked,
  onVerified,
}: {
  comparison: string
  finding: Finding
  /** Null until it is edited, so that it follows a report that is loaded again. */
  draft: string | null
  onDraft: (css: string | null) => void
  credentials?: Credentials
  locked: boolean
  onVerified: (finding: string, verification: Verification) => void
}) {
  const { fix } = finding
  const proposed = fix?.css ?? ''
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

  return (
    <>
      <Section
        title={fix ? 'Proposed fix' : 'Try a fix'}
        action={
          edited &&
          fix && (
            <Button variant="ghost" size="sm" onClick={() => onDraft(null)}>
              Reset
            </Button>
          )
        }
      >
        <CodeEditor
          label="CSS to verify"
          value={css}
          onChange={onDraft}
          placeholder={fix ? undefined : 'selector { property: value }'}
          action={css && <CopyButton text={css} label="Copy the CSS" />}
        />
        {fix?.scope && <Scope scope={fix.scope} />}
        {fix?.media && (
          <p className="mt-1.5 text-muted">
            Applies in <code className="font-mono text-sm text-text">{fix.media}</code>
          </p>
        )}
        {fix?.note && <p className="mt-1.5 text-pretty text-muted">{fix.note}</p>}
      </Section>
      <Section
        title="Measured"
        action={
          <Button
            variant={result && !edited ? 'secondary' : 'default'}
            disabled={busy || locked || !css.trim()}
            onClick={() => void verify()}
            className="min-w-24"
          >
            {busy ? 'Verifying…' : result ? 'Verify again' : 'Verify fix'}
          </Button>
        }
      >
        <div aria-busy={busy} className={cn('transition-opacity duration-150', busy && 'opacity-50')}>
          {result ? (
            <Result value={result} edited={!!result.css && result.css.trim() !== css.trim()} />
          ) : (
            <p className="text-pretty text-muted">
              Not verified. Piper applies the CSS to a temporary copy of the target and counts the changed
              pixels.
            </p>
          )}
        </div>
        {error && (
          <div className="mt-2">
            <Alert role="alert">{error}</Alert>
          </div>
        )}
      </Section>
    </>
  )
}

function Scope({ scope: s }: { scope: NonNullable<FixData['scope']> }) {
  const Icon = s.safe ? ShieldCheck : ShieldAlert
  return (
    <p className="mt-2 flex gap-1.5">
      <Icon
        size={15}
        strokeWidth={1.75}
        aria-hidden
        className={cn('mt-0.5 shrink-0', s.safe ? 'text-good' : 'text-warn')}
      />
      <span className="text-pretty wrap-anywhere">
        <span className={cn('font-medium', !s.safe && 'text-warn')}>
          {s.safe ? 'Safe scope.' : 'Scope not safe.'}
        </span>{' '}
        <span className="text-muted">
          The selector matches {plural(s.matches, 'element')}, {formatInt(s.affected)} with this difference.
          {s.note && ` ${s.note}`}
        </span>
      </span>
    </p>
  )
}

function Alternative({ fix, onUse }: { fix: FixData; onUse: () => void }) {
  const v = fix.verification
  return (
    <li>
      <div className="mb-1 flex min-h-6 items-center justify-between gap-2">
        <p>
          {!v ? (
            <span className="text-muted">Not tried</span>
          ) : v.status === 'failed' ? (
            <>Failed: {v.error || 'it could not be measured.'}</>
          ) : (
            <>
              <span className={cn('font-medium', INK[RESULT[v.status].tone])}>{RESULT[v.status].label}</span>{' '}
              {formatInt(v.beforePixels)} → {formatInt(v.afterPixels)} changed pixels
            </>
          )}
        </p>
        <Button size="sm" onClick={onUse}>
          Edit above
        </Button>
      </div>
      <CodeBlock
        css={fix.css}
        label="Alternative CSS"
        action={<CopyButton text={fix.css} label="Copy this CSS" />}
      />
      {fix.scope && <Scope scope={fix.scope} />}
      {fix.note && <p className="mt-1 text-muted">{fix.note}</p>}
    </li>
  )
}

/** What was measured on the regions: movement, and pictures that are only encoded differently. */
function Pixels({ regions }: { regions: Region[] }) {
  return (
    <ul className="max-h-60 space-y-1 overflow-auto">
      {regions.map((r) => (
        <li key={r.id}>
          <span className="font-medium">{r.id}</span>{' '}
          <span className="text-muted">
            {plural(r.changedPixels, 'pixel')}.{' '}
            {r.shift &&
              `Moved x ${signed(r.shift.x)}, y ${signed(r.shift.y)} px; ${formatPercent(r.shift.residual)} of the changed pixels stay after undoing it. `}
            {r.soft && 'Same picture, resampled or compressed differently.'}
          </span>
        </li>
      ))}
    </ul>
  )
}

function Styles({ styles }: { styles: StyleDiff[] }) {
  const cell = 'py-1 pr-3 text-left align-baseline font-normal'
  return (
    <table className="w-full table-fixed">
      <thead className="text-sm text-muted">
        <tr>
          <th scope="col" className={cn(cell, 'w-[36%]')}>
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
          <tr key={s.property}>
            <th scope="row" className={cn(cell, 'font-mono text-sm wrap-anywhere text-code-name')}>
              {s.property}
              {!s.visual && <span className="block font-sans text-muted">not visible</span>}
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
    <section className="not-first:mt-4">
      <h4 className="mb-1 text-muted">{title}</h4>
      <ul className="space-y-3">
        {rules.map((r, i) => (
          <li key={i} className="font-mono text-sm">
            <div className="flex items-baseline justify-between gap-3">
              <div className="min-w-0">
                <Clamped text={r.selector} />
              </div>
              {r.source && (
                <span className="max-w-[45%] shrink-0 truncate font-sans text-muted" title={r.source}>
                  {fileName(r.source)}
                  {r.line ? `:${r.line}` : ''}
                </span>
              )}
            </div>
            <div className={cn('pl-3 wrap-anywhere', !r.active && 'text-muted')}>
              <span className={cn(!r.active && 'line-through')}>
                <span className={cn(r.active && 'text-code-name')}>{r.property}</span>:{' '}
                <CssValue value={r.value} />
                {r.important && ' !important'}
              </span>
              {!r.active && <span className="font-sans"> overridden</span>}
            </div>
            {r.resolved && r.resolved !== r.value && (
              <div className="pl-3 text-muted">
                = <CssValue value={r.resolved} />
              </div>
            )}
            {r.media && <div className="pl-3 text-muted">@media {r.media.replace(/^@media\s*/, '')}</div>}
            {r.inherited && (
              <div className="pl-3 font-sans text-muted">
                inherited from <Clamped text={r.inherited} />
              </div>
            )}
          </li>
        ))}
      </ul>
    </section>
  )
}

function Breadcrumb({ steps }: { steps: string[] }) {
  const [full, setFull] = useState(false)
  const all = steps.join(' › ')
  const short = steps.map(shortStep).join(' › ')
  return (
    <p className="mt-1 wrap-anywhere text-muted">
      {full ? all : short}{' '}
      {all !== short && (
        <TextLink onClick={() => setFull(!full)}>{full ? 'Show less' : 'Show full path'}</TextLink>
      )}
    </p>
  )
}

function Element({ side, element: e }: { side: 'Reference' | 'Target'; element?: ElementRef }) {
  const name = side.toLowerCase()
  return (
    <section>
      <div className="flex min-h-6 items-center justify-between">
        <h4 className="text-muted">{side}</h4>
        {e && <CopyButton text={e.selector} label={`Copy the full ${name} selector`} />}
      </div>
      {!e ? (
        <p>None.</p>
      ) : (
        <>
          <div className="font-mono text-sm">
            <Clamped text={e.selector} />
          </div>
          {!!e.breadcrumb?.length && <Breadcrumb steps={e.breadcrumb} />}
          <p className="mt-1 text-muted">
            {px(e.rect.w)} × {px(e.rect.h)} at {px(e.rect.x)}, {px(e.rect.y)}
          </p>
          {e.html && (
            <div className="relative mt-2 rounded-lg bg-raised">
              <pre
                tabIndex={0}
                aria-label={`${side} HTML`}
                className="max-h-36 overflow-auto rounded-lg py-2.5 pr-9 pl-3 font-mono text-sm wrap-anywhere whitespace-pre-wrap"
              >
                {e.html}
              </pre>
              <CopyButton
                text={e.html}
                label={`Copy the ${name} HTML`}
                className="absolute top-1.5 right-1.5"
              />
            </div>
          )}
        </>
      )}
    </section>
  )
}
