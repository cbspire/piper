import type { Category, Severity, Viewport } from '../api/types'

const integer = new Intl.NumberFormat('en')
export const formatInt = (n: number) => integer.format(Math.round(n))

/** One decimal, and never "100%" for pages that differ. */
export function formatSimilarity(value: number): string {
  if (value >= 1) return '100%'
  return `${(Math.floor(value * 1000) / 10).toFixed(1)}%`
}

export const formatPercent = (value: number) => `${Math.round(value * 100)}%`

/** "body#top.home.page" as "body#top": the tag with its id, or else its first class. */
export function shortStep(step: string): string {
  const name = String.raw`(?:\\.|[\w-]|[^\x00-\x7f])+`
  const tag = new RegExp(`^${name}`).exec(step)?.[0] ?? ''
  const mark = new RegExp(`#${name}`).exec(step) ?? new RegExp(`\\.${name}`).exec(step)
  return tag + (mark?.[0] ?? '') || step
}

/** The last element of a selector, short enough for one line. */
export const shortSelector = (selector: string) => shortStep(selector.split(/\s*>\s*/).at(-1) ?? selector)

/** "−66%" for a number that went down to a third. */
export function formatChange(before: number, after: number): string {
  if (before === after) return '0%'
  if (!before) return `+${formatInt(after)}`
  const change = (after - before) / before
  // Never "−100%" while something is left.
  const percent = after > 0 && change < -0.99 ? 99 : Math.max(1, Math.round(Math.abs(change) * 100))
  return `${change < 0 ? '−' : '+'}${formatInt(percent)}%`
}

/** CSS px with at most one decimal. */
export const px = (n: number) => String(Math.round(n * 10) / 10)

export function formatDuration(ms: number): string {
  const seconds = Math.max(0, ms) / 1000
  if (seconds < 10) return `${seconds.toFixed(1)} s`
  if (seconds < 60) return `${Math.floor(seconds)} s`
  return `${Math.floor(seconds / 60)} min ${String(Math.floor(seconds % 60)).padStart(2, '0')} s`
}

const time = new Intl.DateTimeFormat(undefined, { hour: '2-digit', minute: '2-digit' })
const day = new Intl.DateTimeFormat(undefined, { day: 'numeric', month: 'short' })
const full = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' })

export function formatTime(iso: string, now = new Date()): string {
  const date = new Date(iso)
  if (Number.isNaN(date.getTime())) return ''
  const sameDay = date.toDateString() === now.toDateString()
  return sameDay ? time.format(date) : `${day.format(date)}, ${time.format(date)}`
}

export function formatDateTime(iso: string): string {
  const date = new Date(iso)
  return Number.isNaN(date.getTime()) ? '' : full.format(date)
}

/** A URL without its scheme and trailing slash. */
export const shortUrl = (url: string) => url.replace(/^https?:\/\//, '').replace(/\/$/, '')

export const viewportSize = (v: Viewport) => `${v.width}×${v.height}${v.dpr !== 1 ? ` @${v.dpr}` : ''}`
export const viewportName = (v: Viewport) =>
  v.name === 'desktop' ? 'Desktop' : v.name === 'mobile' ? 'Mobile' : viewportSize(v)

export const SEVERITY_LABEL: Record<Severity, string> = {
  high: 'High',
  medium: 'Medium',
  low: 'Low',
  info: 'Info',
}

export const CATEGORY_LABEL: Record<Category, string> = {
  color: 'Color',
  typography: 'Typography',
  spacing: 'Spacing',
  layout: 'Layout',
  content: 'Content',
  missing: 'Missing',
  extra: 'Extra',
  unknown: 'Unknown',
}

export const plural = (n: number, one: string, many = `${one}s`) => `${formatInt(n)} ${n === 1 ? one : many}`

const COLOR =
  /#(?:[0-9a-f]{8}|[0-9a-f]{6}|[0-9a-f]{3,4})\b|\b(?:rgba?|hsla?|oklch|oklab|lab|lch|hwb|color)\([^()]*\)/i

/** The first colour in a CSS value, for its swatch. */
export const findColor = (value: string): string | null => COLOR.exec(value)?.[0] ?? null
