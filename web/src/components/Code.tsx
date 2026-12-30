import { memo, useMemo, type ReactNode } from 'react'
import { cn } from '../lib/cn'
import { tokenize, type TokenType } from '../lib/css'

const COLOR: Record<TokenType, string> = {
  selector: 'font-medium text-text',
  at: 'text-text',
  property: 'text-code-name',
  value: 'text-code-value',
  punctuation: 'text-muted',
  comment: 'text-muted',
  space: '',
}

/** Captured text only ever becomes text nodes. */
export const Highlighted = memo(function Highlighted({ css }: { css: string }) {
  const tokens = useMemo(() => tokenize(css), [css])
  return tokens.map((t, i) => (
    <span key={i} className={COLOR[t.type]}>
      {t.text}
    </span>
  ))
})

const FRAME = 'relative rounded-lg bg-raised'

export function CodeBlock({
  css,
  label,
  action,
  className,
}: {
  css: string
  label: string
  action?: ReactNode
  className?: string
}) {
  return (
    <div className={cn(FRAME, className)}>
      <pre tabIndex={0} aria-label={label} className="code-under max-h-96 overflow-auto rounded-lg">
        <Highlighted css={css} />
      </pre>
      {action && <div className="absolute top-1.5 right-1.5">{action}</div>}
    </div>
  )
}

export function CodeEditor({
  value,
  onChange,
  label,
  placeholder,
  action,
}: {
  value: string
  onChange: (value: string) => void
  label: string
  placeholder?: string
  action?: ReactNode
}) {
  return (
    <div
      className={cn(
        FRAME,
        'border border-field has-[textarea:focus-visible]:outline-2 has-[textarea:focus-visible]:outline-text',
      )}
    >
      <div className="grid max-h-96 min-h-16 overflow-auto rounded-lg">
        <pre aria-hidden className="code-under pointer-events-none">
          <Highlighted css={value} />
          {'\n'}
        </pre>
        <textarea
          aria-label={label}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          spellCheck={false}
          autoCapitalize="off"
          autoComplete="off"
          rows={1}
          placeholder={placeholder}
          className="code-over"
        />
      </div>
      {action && <div className="absolute top-1.5 right-1.5">{action}</div>}
    </div>
  )
}
