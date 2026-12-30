import type { Cookie, CreateRequest, Credentials, Options, Viewport } from '../api/types'

export const DESKTOP: Viewport = { name: 'desktop', width: 1440, height: 900, dpr: 1, mobile: false }
export const MOBILE: Viewport = { name: 'mobile', width: 390, height: 844, dpr: 2, mobile: true }

const MS = 1e6
const SECOND = 1e9

/** What the form edits: text, so that a half-typed value is kept as it is. */
export interface FormState {
  reference: string
  target: string
  project: string
  desktop: boolean
  mobile: boolean
  custom: Viewport[]
  colorScheme: 'light' | 'dark'
  threshold: string
  waitUntil: 'load' | 'networkidle'
  waitSelector: string
  waitExtra: string // ms
  timeout: string // s
  ignoreSelectors: string
  hideSelectors: string
  allowInternal: string
  userAgent: string
  verify: boolean
  checkStability: boolean
  referenceHeaders: string
  referenceCookies: string
  targetHeaders: string
  targetCookies: string
  /** Options the form does not show, e.g. from a report that is run again. */
  rest: Partial<Options>
}

export const EMPTY_FORM: FormState = {
  reference: '',
  target: '',
  project: '',
  desktop: true,
  mobile: false,
  custom: [],
  colorScheme: 'light',
  threshold: '0.1',
  waitUntil: 'networkidle',
  waitSelector: '',
  waitExtra: '300',
  timeout: '300',
  ignoreSelectors: '',
  hideSelectors: '',
  allowInternal: '',
  userAgent: '',
  verify: false,
  checkStability: false,
  referenceHeaders: '',
  referenceCookies: '',
  targetHeaders: '',
  targetCookies: '',
  rest: {},
}

const sameViewport = (a: Viewport, b: Viewport) =>
  a.width === b.width && a.height === b.height && a.dpr === b.dpr && a.mobile === b.mobile

/** "1280x800" or "390x844@3". */
export function parseViewport(text: string): Viewport | null {
  const match = /^\s*(\d{2,5})\s*[x×*]\s*(\d{2,5})\s*(?:@\s*(\d+(?:\.\d+)?)x?)?\s*$/i.exec(text)
  if (!match) return null
  const width = Number(match[1])
  const height = Number(match[2])
  const dpr = match[3] ? Number(match[3]) : 1
  if (width < 200 || width > 5000 || height < 200 || height > 5000 || dpr < 0.5 || dpr > 4) return null
  return { name: `${width}x${height}`, width, height, dpr, mobile: false }
}

/** Accepts "example.org/page" too; returns null when it is not an http(s) URL. */
export function parseUrl(text: string): string | null {
  const trimmed = text.trim()
  if (!trimmed || /\s/.test(trimmed)) return null
  const local = /^(localhost|127\.|\[::1\])/i.test(trimmed)
  const candidate = /^[a-z][a-z0-9+.-]*:\/\//i.test(trimmed)
    ? trimmed
    : `${local ? 'http' : 'https'}://${trimmed}`
  try {
    const url = new URL(candidate)
    return (url.protocol === 'http:' || url.protocol === 'https:') && url.hostname ? url.href : null
  } catch {
    return null
  }
}

export const lines = (text: string) =>
  text
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean)

export function parseHeaders(text: string): Record<string, string> | null {
  const headers: Record<string, string> = {}
  for (const line of lines(text)) {
    const match = /^([!#$%&'*+.^_`|~0-9a-z-]+)\s*:\s*(.*)$/i.exec(line)
    if (!match?.[1]) return null
    headers[match[1]] = match[2] ?? ''
  }
  return headers
}

/** "name=value" pairs, separated by a semicolon or a new line. */
export function parseCookies(text: string): Cookie[] | null {
  const cookies: Cookie[] = []
  for (const part of text.split(/[;\n]/)) {
    const pair = part.trim()
    if (!pair) continue
    const at = pair.indexOf('=')
    if (at < 1) return null
    cookies.push({ name: pair.slice(0, at).trim(), value: pair.slice(at + 1).trim() })
  }
  return cookies
}

export type FormErrors = Partial<Record<keyof FormState | 'viewports', string>>

const ADVANCED: (keyof FormState)[] = [
  'threshold',
  'waitExtra',
  'timeout',
  'referenceHeaders',
  'targetHeaders',
  'referenceCookies',
  'targetCookies',
]
export const hasAdvancedError = (errors: FormErrors) => ADVANCED.some((k) => errors[k])

const numberIn = (text: string, min: number, max: number) => {
  const n = Number(text)
  return text.trim() !== '' && Number.isFinite(n) && n >= min && n <= max ? n : null
}

export function viewportsOf(form: FormState): Viewport[] {
  return [...(form.desktop ? [DESKTOP] : []), ...(form.mobile ? [MOBILE] : []), ...form.custom]
}

export function buildOptions(form: FormState): Partial<Options> {
  return {
    ...form.rest,
    viewport: viewportsOf(form)[0] ?? DESKTOP,
    colorScheme: form.colorScheme,
    threshold: Number(form.threshold),
    waitUntil: form.waitUntil,
    waitSelector: form.waitSelector.trim(),
    waitExtra: Math.round(Number(form.waitExtra) * MS),
    timeout: Math.round(Number(form.timeout) * SECOND),
    ignoreSelectors: lines(form.ignoreSelectors),
    hideSelectors: lines(form.hideSelectors),
    allowInternal: lines(form.allowInternal),
    userAgent: form.userAgent.trim(),
    verify: form.verify,
    checkStability: form.checkStability,
  }
}

const credentials = (headers: Record<string, string>, cookies: Cookie[]): Credentials | undefined =>
  Object.keys(headers).length || cookies.length ? { headers, cookies } : undefined

export function buildRequest(form: FormState): { request?: CreateRequest; errors: FormErrors } {
  const errors: FormErrors = {}
  const reference = parseUrl(form.reference)
  const target = parseUrl(form.target)
  if (!reference) errors.reference = 'Enter an http or https URL.'
  if (!target) errors.target = 'Enter an http or https URL.'
  const viewports = viewportsOf(form)
  if (!viewports.length) errors.viewports = 'Select a viewport.'
  if (numberIn(form.threshold, 0, 1) === null) errors.threshold = 'From 0 to 1.'
  if (numberIn(form.waitExtra, 0, 60_000) === null) errors.waitExtra = 'From 0 to 60000 ms.'
  if (numberIn(form.timeout, 5, 1800) === null) errors.timeout = 'From 5 to 1800 s.'
  const referenceHeaders = parseHeaders(form.referenceHeaders)
  const targetHeaders = parseHeaders(form.targetHeaders)
  const referenceCookies = parseCookies(form.referenceCookies)
  const targetCookies = parseCookies(form.targetCookies)
  if (!referenceHeaders) errors.referenceHeaders = 'One "Name: value" per line.'
  if (!targetHeaders) errors.targetHeaders = 'One "Name: value" per line.'
  if (!referenceCookies) errors.referenceCookies = 'Use "name=value; name=value".'
  if (!targetCookies) errors.targetCookies = 'Use "name=value; name=value".'
  if (
    Object.keys(errors).length ||
    !reference ||
    !target ||
    !referenceHeaders ||
    !targetHeaders ||
    !referenceCookies ||
    !targetCookies
  )
    return { errors }

  const referenceSide = credentials(referenceHeaders, referenceCookies)
  const targetSide = credentials(targetHeaders, targetCookies)
  return {
    errors,
    request: {
      reference,
      target,
      ...(form.project ? { project: form.project } : {}),
      viewports,
      options: buildOptions(form),
      ...(referenceSide || targetSide
        ? { credentials: { reference: referenceSide, target: targetSide } }
        : {}),
    },
  }
}

const number = (value: number | undefined, unit: number, fallback: string) =>
  value === undefined ? fallback : String(value / unit)

/** Fills the form from saved options. Credentials are never saved, so they stay empty. */
export function formFrom(
  pair: { reference: string; target: string; project?: string },
  options: Partial<Options> = {},
  viewports: Viewport[] = options.viewport ? [options.viewport] : [DESKTOP],
): FormState {
  const list = (items?: string[] | null) => (items ?? []).join('\n')
  return {
    ...EMPTY_FORM,
    reference: pair.reference,
    target: pair.target,
    project: pair.project ?? '',
    desktop: viewports.some((v) => sameViewport(v, DESKTOP)),
    mobile: viewports.some((v) => sameViewport(v, MOBILE)),
    custom: viewports.filter((v) => !sameViewport(v, DESKTOP) && !sameViewport(v, MOBILE)),
    colorScheme: options.colorScheme === 'dark' ? 'dark' : 'light',
    threshold: number(options.threshold, 1, EMPTY_FORM.threshold),
    waitUntil: options.waitUntil === 'load' ? 'load' : 'networkidle',
    waitSelector: options.waitSelector ?? '',
    waitExtra: number(options.waitExtra, MS, EMPTY_FORM.waitExtra),
    timeout: number(options.timeout, SECOND, EMPTY_FORM.timeout),
    ignoreSelectors: list(options.ignoreSelectors),
    hideSelectors: list(options.hideSelectors),
    allowInternal: list(options.allowInternal),
    userAgent: options.userAgent ?? '',
    verify: options.verify ?? false,
    checkStability: options.checkStability ?? false,
    rest: options,
  }
}

/** How many advanced options differ from the defaults; shown next to the closed section. */
export function countChanged(form: FormState): number {
  const keys: (keyof FormState)[] = [
    'colorScheme',
    'waitUntil',
    'waitSelector',
    'ignoreSelectors',
    'hideSelectors',
    'allowInternal',
    'userAgent',
    'verify',
    'checkStability',
    ...ADVANCED,
  ]
  return keys.filter((k) => form[k] !== EMPTY_FORM[k]).length
}
