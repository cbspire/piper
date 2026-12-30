import type { ComparisonRecord, ElementRef, Finding, Report, Viewport } from '../src/api/types'
import { DESKTOP } from '../src/lib/form'

export const REFERENCE = 'https://reference.example/'
export const TARGET = 'https://target.example/'

export const element = (selector: string, y: number, more: Partial<ElementRef> = {}): ElementRef => ({
  node: 1,
  selector,
  tag: 'a',
  kind: 'element',
  html: `<a class="x">${selector}</a>`,
  breadcrumb: ['html', 'body', selector],
  rect: { x: 100, y, w: 200, h: 40 },
  ...more,
})

export const finding = (id: string, more: Partial<Finding> = {}): Finding => ({
  id,
  title: `Finding ${id}`,
  severity: 'medium',
  category: 'color',
  regions: [],
  reference: element(`.ref-${id}`, 300),
  target: element(`.tgt-${id}`, 400),
  matchConfidence: 0.9,
  styles: [],
  cause: { status: 'probable', confidence: 0.8, summary: 'A rule differs.', evidence: ['One fact'] },
  cascaded: 0,
  changedPixels: 1200,
  ...more,
})

export const FINDINGS: Finding[] = [
  finding('f1', {
    title: 'Button is teal instead of blue',
    severity: 'high',
    styles: [
      {
        property: 'background-color',
        reference: 'rgb(37, 82, 204)',
        target: 'rgb(24, 128, 120)',
        category: 'appearance',
        visual: true,
      },
    ],
    cause: {
      status: 'confirmed',
      confidence: 1,
      summary: 'The brand variable differs.',
      evidence: null,
      rules: [
        {
          selector: '.button',
          property: 'background',
          value: 'var(--brand)',
          resolved: '#188078',
          active: true,
          source: 'https://target.example/theme.css?v=2',
          line: 212,
        },
      ],
    },
    fix: {
      selector: '.button',
      declarations: [],
      css: '.button { background: #2552cc }',
      verification: {
        status: 'resolved',
        css: '.button { background: #2552cc }',
        beforePixels: 8640,
        afterPixels: 0,
        pageBefore: 20000,
        pageAfter: 11360,
        improvement: 1,
        restored: true,
        verifiedAt: '2026-01-01T10:00:00Z',
      },
    },
  }),
  finding('f2', {
    title: 'Heading is smaller <img src=x onerror=alert(1)>',
    category: 'typography',
    fix: { selector: 'h1', declarations: [], css: 'h1 { font-size: 48px }' },
  }),
  finding('f3', {
    title: 'Banner is only in the target',
    severity: 'high',
    category: 'extra',
    reference: undefined,
    target: element('.banner', 100, { rect: { x: 0, y: 100, w: 1440, h: 100 } }),
  }),
]

export const record = (id: string, more: Partial<ComparisonRecord> = {}): ComparisonRecord => ({
  id,
  group: 'g1',
  reference: REFERENCE,
  target: TARGET,
  viewport: DESKTOP,
  status: 'done',
  stage: '',
  createdAt: '2026-01-01T10:00:00Z',
  ...more,
})

export function report(id = 'c1', findings = FINDINGS, viewport: Viewport = DESKTOP): Report {
  const side = (url: string, height: number) => ({
    url,
    finalUrl: url,
    title: 'Page',
    capturedAt: '2026-01-01T10:00:00Z',
    width: viewport.width * viewport.dpr,
    height: height * viewport.dpr,
  })
  return {
    schemaVersion: '1.0',
    tool: 'piper test',
    id,
    group: 'g1',
    createdAt: '2026-01-01T10:00:00Z',
    durationMs: 9000,
    browser: 'Chrome/143',
    options: {
      viewport,
      colorScheme: 'light',
      waitUntil: 'networkidle',
      waitExtra: 3e8,
      navTimeout: 45e9,
      timeout: 3e11,
      scroll: true,
      threshold: 0.1,
      antiAliasing: true,
      minRegionArea: 4,
      verify: true,
      maxVerify: 12,
    },
    reference: side(REFERENCE, 2000),
    target: side(TARGET, 2100),
    summary: {
      similarity: findings.length ? 0.9996 : 1,
      rawSimilarity: 0.7,
      changedPixels: findings.length ? 20000 : 0,
      rawChangedPixels: 90000,
      comparedPixels: 2880000,
      ignoredPixels: 0,
      regions: findings.length,
      findings: findings.length,
      bySeverity: {},
      matchedElements: 12,
      unmatchedReference: 0,
      unmatchedTarget: 1,
      implementationOnly: 1,
      identical: !findings.length,
    },
    findings,
    regions: findings.map((_, i) => ({ id: `r${i + 1}`, changedPixels: 100, meanDelta: 0.2 })),
    bands: [
      { referenceY: 0, targetY: 0, h: 100 },
      { referenceY: -1, targetY: 100, h: 100 },
      { referenceY: 100, targetY: 200, h: 1900 },
    ],
    unmatched: findings.length
      ? [{ side: 'target', element: element('.banner', 100, { text: 'Offer' }) }]
      : [],
    implementation: findings.length ? [{ kind: 'tag', summary: 'A button instead of a link' }] : [],
    ignored: [],
    warnings: [],
  }
}
