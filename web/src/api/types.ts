// Mirrors internal/model and the HTTP API in docs/architecture.md. Go encodes a
// nil slice as null, so the client passes every report through normalizeReport.

export interface Rect {
  x: number
  y: number
  w: number
  h: number
}

export interface Viewport {
  name: string
  width: number
  height: number
  dpr: number
  mobile: boolean
}

export interface Options {
  viewport: Viewport
  colorScheme: 'light' | 'dark'
  userAgent?: string
  locale?: string
  waitUntil: 'load' | 'networkidle'
  waitSelector?: string
  /** Nanoseconds, like every duration. */
  waitExtra: number
  navTimeout: number
  timeout: number
  scroll: boolean
  threshold: number
  antiAliasing: boolean
  minRegionArea: number
  ignoreSelectors?: string[]
  ignoreRegions?: Rect[]
  hideSelectors?: string[]
  /** Loads each page twice and ignores what changes between visits. */
  checkStability?: boolean
  verify: boolean
  maxVerify: number
  verifyBudget?: number
  allowInternal?: string[]
}

export interface Cookie {
  name: string
  value: string
  domain?: string
  path?: string
}

export interface Credentials {
  headers?: Record<string, string>
  cookies?: Cookie[]
}

export type Severity = 'high' | 'medium' | 'low' | 'info'
export type Category =
  'color' | 'typography' | 'spacing' | 'layout' | 'content' | 'missing' | 'extra' | 'unknown'
export type CauseStatus = 'confirmed' | 'probable' | 'unexplained'

export interface Rule {
  selector: string
  property: string
  value: string
  resolved?: string
  important?: boolean
  active: boolean
  inherited?: string
  media?: string
  source?: string
  line?: number
  column?: number
}

export interface Region {
  id: string
  reference?: Rect
  target?: Rect
  changedPixels: number
  meanDelta: number
  /** The local movement that makes both sides most alike, target minus reference. */
  shift?: { x: number; y: number; residual: number }
  /** The same picture, resampled or compressed differently. */
  soft?: boolean
}

export interface ElementRef {
  node: number
  selector: string
  tag: string
  kind: 'element' | 'text' | 'pseudo'
  role?: string
  name?: string
  text?: string
  html: string
  breadcrumb: string[] | null
  rect: Rect
}

export interface StyleDiff {
  property: string
  reference: string
  target: string
  category: string
  visual: boolean
}

export interface Cause {
  status: CauseStatus
  confidence: number
  summary: string
  evidence: string[] | null
  selector?: string
  property?: string
  rules?: Rule[]
  referenceRules?: Rule[]
  declaration?: string
}

export interface Verification {
  status: 'improved' | 'resolved' | 'unchanged' | 'regressed' | 'failed'
  css: string
  beforePixels: number
  afterPixels: number
  pageBefore: number
  pageAfter: number
  improvement: number
  restored: boolean
  error?: string
  verifiedAt: string
}

export interface Fix {
  selector: string
  media?: string
  declarations: { property: string; value: string; previous?: string }[] | null
  css: string
  note?: string
  /** The elements the selector matches in the target, and those of them that have the difference. */
  scope?: { matches: number; affected: number; safe: boolean; note?: string }
  verification?: Verification
}

/** A difference left out of the findings, because another one explains it. */
export interface Suppressed {
  regions?: string[] | null
  element?: ElementRef
  /** The finding that explains it. */
  by?: string
  reason?: string
}

/** Every fix that helped, measured together on the whole page. */
export interface CombinedFix {
  css: string
  findings: string[]
  beforePixels: number
  afterPixels: number
}

export interface Finding {
  id: string
  title: string
  severity: Severity
  category: Category
  regions: string[]
  reference?: ElementRef
  target?: ElementRef
  matchConfidence: number
  /** Changed pixels the cause accounts for; the server sorts by it. */
  impact?: number
  styles: StyleDiff[]
  offset?: Rect
  cause: Cause
  fix?: Fix
  /** Other candidate causes for the same pixels, best first. */
  alternatives?: Fix[]
  occurrences?: Occurrence[]
  cascaded: number
  changedPixels: number
}

export interface Occurrence {
  reference?: ElementRef
  target?: ElementRef
}

export interface Band {
  referenceY: number
  targetY: number
  h: number
}

export interface Summary {
  similarity: number
  rawSimilarity: number
  changedPixels: number
  rawChangedPixels: number
  comparedPixels: number
  ignoredPixels: number
  regions: number
  findings: number
  bySeverity: Partial<Record<Severity, number>> | null
  matchedElements: number
  unmatchedReference: number
  unmatchedTarget: number
  implementationOnly: number
  identical: boolean
}

export interface Side {
  url: string
  finalUrl: string
  title: string
  capturedAt: string
  width: number
  height: number
}

export interface ImplementationNote {
  kind: string
  summary: string
  reference?: ElementRef
  target?: ElementRef
  styles?: StyleDiff[]
}

export interface Unmatched {
  side: 'reference' | 'target'
  element: ElementRef
}

export interface Report {
  schemaVersion: string
  tool: string
  id: string
  group?: string
  createdAt: string
  durationMs: number
  browser: string
  options: Options
  reference: Side
  target: Side
  summary: Summary
  findings: Finding[]
  combinedFix?: CombinedFix
  /** For debugging, capped; suppressedTotal counts all. */
  suppressed?: Suppressed[] | null
  suppressedTotal?: number
  regions: Region[]
  bands: Band[]
  unmatched: Unmatched[]
  implementation: ImplementationNote[]
  ignored: Rect[]
  unstable?: { side: 'reference' | 'target'; rect: Rect; selector?: string; reason: string }[]
  warnings: string[]
}

export type Status = 'queued' | 'running' | 'done' | 'failed' | 'cancelled'

export interface ComparisonRecord {
  id: string
  group: string
  project?: string
  reference: string
  target: string
  viewport: Viewport
  status: Status
  /** "verifying" with the status "done" while fixes are tried on a finished comparison. */
  stage: string
  error?: string
  createdAt: string
  finishedAt?: string
  summary?: Summary
}

export interface Project {
  id: string
  name: string
  reference: string
  target: string
  options: Partial<Options>
  createdAt: string
}

export interface Health {
  version: string
  chromium: string
  authRequired: boolean
}

export interface CreateRequest {
  reference: string
  target: string
  project?: string
  viewports: Viewport[]
  options: Partial<Options>
  credentials?: { reference?: Credentials; target?: Credentials }
}

export type ArtifactName = 'reference.png' | 'target.png' | 'diff.png' | 'heatmap.png' | 'mask.png'
