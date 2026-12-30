// Development only: answers the HTTP API of docs/architecture.md with invented
// comparisons and generated screenshots, so the interface can be worked on
// without the Go server. Nothing here is part of the build.
//
//   pnpm mock                       listens on 127.0.0.1:7373
//   PIPER_MOCK_TOKEN=x pnpm mock    asks for a token
//   PIPER_MOCK_DIST=1 pnpm mock     also serves web/dist with the strict policy
import { existsSync, readFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { extname, join, normalize } from 'node:path'
import { fileURLToPath } from 'node:url'
import { crc32, deflateSync } from 'node:zlib'

const PORT = Number(process.env.PORT ?? 7373)
const TOKEN = process.env.PIPER_MOCK_TOKEN ?? ''
const DIST = process.env.PIPER_MOCK_DIST ? fileURLToPath(new URL('../dist', import.meta.url)) : ''
const REFERENCE = 'https://reference.example/pricing'
const TARGET = 'https://target.example/pricing'

// Images ---------------------------------------------------------------------

class Picture {
  constructor(width, height, dpr) {
    Object.assign(this, { width: width * dpr, height: height * dpr, dpr })
    this.data = Buffer.alloc(this.width * this.height * 3, 255)
  }
  rect(x, y, w, h, [r, g, b]) {
    const d = this.dpr
    const x0 = Math.max(0, Math.round(x * d))
    const x1 = Math.min(this.width, Math.round((x + w) * d))
    for (
      let row = Math.max(0, Math.round(y * d));
      row < Math.min(this.height, Math.round((y + h) * d));
      row++
    ) {
      for (let i = (row * this.width + x0) * 3; i < (row * this.width + x1) * 3; i += 3) {
        this.data[i] = r
        this.data[i + 1] = g
        this.data[i + 2] = b
      }
    }
  }
  /** Bars in place of words. */
  text(x, y, w, size, color, seed = 1) {
    let at = x
    let n = seed
    while (at < x + w) {
      n = (n * 1103515245 + 12345) & 0x7fffffff
      const word = Math.min(size * (1 + (n % 5) * 0.7), x + w - at)
      this.rect(at, y, word, size * 0.62, color)
      at += word + size * 0.4
    }
  }
  map(fn) {
    for (let i = 0; i < this.data.length; i += 3) fn(this.data, i)
  }
  png() {
    const stride = this.width * 3
    const raw = Buffer.alloc((stride + 1) * this.height)
    for (let y = 0; y < this.height; y++)
      this.data.copy(raw, y * (stride + 1) + 1, y * stride, (y + 1) * stride)
    const chunk = (type, body) => {
      const head = Buffer.alloc(8)
      head.writeUInt32BE(body.length)
      head.write(type, 4)
      const tail = Buffer.alloc(4)
      tail.writeUInt32BE(crc32(Buffer.concat([Buffer.from(type), body])))
      return Buffer.concat([head, body, tail])
    }
    const header = Buffer.alloc(13)
    header.writeUInt32BE(this.width)
    header.writeUInt32BE(this.height, 4)
    header.set([8, 2, 0, 0, 0], 8)
    return Buffer.concat([
      Buffer.from('89504e470d0a1a0a', 'hex'),
      chunk('IHDR', header),
      chunk('IDAT', deflateSync(raw, { level: 3 })),
      chunk('IEND', Buffer.alloc(0)),
    ])
  }
}

const INK = [28, 32, 44]
const GREY = [120, 126, 140]
const PALE = [238, 241, 246]
const BLUE = [37, 82, 204]
const TEAL = [24, 128, 120]

/** Draws one side and returns where its parts are. */
function draw(viewport, target) {
  const { width: w, dpr, mobile } = viewport
  const m = mobile ? 20 : 120
  const inner = w - 2 * m
  const columns = mobile ? 1 : 3
  const banner = target ? 120 : 0
  const rows = 6
  const cardHeight = 260
  const gap = target ? 16 : 24
  const quote = target ? 0 : 280
  const cardsTop = 560 + banner
  const cardsHeight = Math.ceil((rows * 3) / columns) * (cardHeight + 24)
  const height = cardsTop + cardsHeight + quote + 620
  const p = new Picture(w, height, dpr)
  const at = {}

  p.rect(0, 0, w, 64, [255, 255, 255])
  p.rect(0, 63, w, 1, [220, 224, 232])
  p.rect(m, 22, 90, 20, INK)
  if (!mobile) for (let i = 0; i < 4; i++) p.text(m + 520 + i * 130, 27, 80, 14, GREY, i + 2)
  if (banner) {
    at.banner = { x: 0, y: 64, w, h: banner }
    p.rect(0, 64, w, banner, [255, 236, 190])
    p.text(m, 64 + 50, inner * 0.7, 18, INK, 9)
  }
  p.rect(0, 64 + banner, w, 400, PALE)
  at.title = { x: m, y: 140 + banner, w: Math.min(inner, 720), h: 52 }
  p.text(m, 146 + banner, Math.min(inner, target ? 640 : 700), target ? 44 : 48, INK, 4)
  p.text(m, 230 + banner, Math.min(inner, 560), 18, GREY, 5)
  p.text(m, 262 + banner, Math.min(inner, 480), 18, GREY, 6)
  at.button = { x: m, y: 330 + banner, w: 180, h: 48 }
  p.rect(m, 330 + banner, 180, 48, target ? TEAL : BLUE)
  p.text(m + 36, 347 + banner, 108, 18, [255, 255, 255], 7)

  at.cards = []
  const cw = (inner - (columns - 1) * gap) / columns
  for (let i = 0; i < rows * 3; i++) {
    const x = m + (i % columns) * (cw + gap)
    const y = cardsTop + Math.floor(i / columns) * (cardHeight + 24)
    at.cards.push({ x, y, w: cw, h: cardHeight })
    p.rect(x, y, cw, cardHeight, [214, 219, 229])
    p.rect(x + 1, y + 1, cw - 2, cardHeight - 2, [255, 255, 255])
    p.rect(
      x + 24,
      y + 24,
      40,
      40,
      [
        [250, 176, 90],
        [120, 160, 240],
        [140, 200, 160],
      ][i % 3],
    )
    p.text(x + 24, y + 88, cw * 0.6, 20, INK, i + 11)
    for (let l = 0; l < 4; l++) p.text(x + 24, y + 126 + l * 26, cw - 48 - l * 14, 14, GREY, i * 7 + l)
  }
  let y = cardsTop + cardsHeight + 20
  if (quote) {
    at.quote = { x: m, y, w: inner, h: quote - 40 }
    p.rect(m, y, inner, quote - 40, PALE)
    p.text(m + 40, y + 60, inner - 80, 28, INK, 21)
    p.text(m + 40, y + 110, inner * 0.5, 28, INK, 22)
    y += quote
  }
  at.footer = { x: 0, y, w, h: height - y }
  p.rect(0, y, w, height - y, target ? [20, 24, 36] : INK)
  for (let i = 0; i < 12; i++)
    p.text(
      m + (i % (mobile ? 2 : 4)) * (inner / (mobile ? 2 : 4)),
      y + 60 + Math.floor(i / 4) * 40,
      120,
      14,
      [170, 176, 190],
      i + 30,
    )
  return { picture: p, at, height, cardsTop, quote, banner }
}

const scenes = new Map()
function scene(viewport) {
  const key = `${viewport.width}x${viewport.height}@${viewport.dpr}`
  if (scenes.has(key)) return scenes.get(key)
  const ref = draw(viewport, false)
  const tgt = draw(viewport, true)
  const bands = [
    { referenceY: 0, targetY: 0, h: 64 },
    { referenceY: -1, targetY: 64, h: tgt.banner },
    { referenceY: 64, targetY: 64 + tgt.banner, h: ref.at.quote.y - 64 },
    { referenceY: ref.at.quote.y, targetY: -1, h: ref.quote },
    { referenceY: ref.at.footer.y, targetY: tgt.at.footer.y, h: ref.at.footer.h },
  ]
  const { dpr } = viewport
  const width = ref.picture.width
  const diff = new Picture(viewport.width, ref.height, dpr)
  const heat = new Picture(viewport.width, ref.height, dpr)
  const mask = new Picture(viewport.width, ref.height, dpr)
  const source = ref.picture.data
  const both = bands.filter((b) => b.referenceY >= 0 && b.targetY >= 0)
  let index = 0
  diff.map((d, i) => {
    const row = Math.floor(index++ / width) / dpr
    const band = both.find((b) => row >= b.referenceY && row < b.referenceY + b.h)
    const other = band ? i + Math.round((band.targetY - band.referenceY) * dpr) * width * 3 : -1
    const t = tgt.picture.data
    const changed =
      !band ||
      Math.abs(source[i] - t[other]) +
        Math.abs(source[i + 1] - t[other + 1]) +
        Math.abs(source[i + 2] - t[other + 2]) >
        30
    const grey = 200 + (source[i] + source[i + 1] + source[i + 2]) / 14
    d.set(changed ? [214, 0, 28] : [grey, grey, grey], i)
    heat.data.set(changed ? [255, 140 - (i % 90), 40] : [grey * 0.25, grey * 0.25, grey * 0.35], i)
    mask.data.set(changed ? [255, 255, 255] : [0, 0, 0], i)
  })
  const result = {
    ref,
    tgt,
    bands,
    images: {
      'reference.png': ref.picture.png(),
      'target.png': tgt.picture.png(),
      'diff.png': diff.png(),
      'heatmap.png': heat.png(),
      'mask.png': mask.png(),
    },
  }
  scenes.set(key, result)
  return result
}

// Reports --------------------------------------------------------------------

const DESKTOP = { name: 'desktop', width: 1440, height: 900, dpr: 1, mobile: false }
const MOBILE = { name: 'mobile', width: 390, height: 844, dpr: 2, mobile: true }
const CSS_URL = 'https://target.example/assets/css/theme.min.css?v=41'

const element = (selector, tag, rect, html, text) => ({
  node: 1,
  selector,
  tag,
  kind: 'element',
  text,
  html,
  breadcrumb: ['html', 'body', 'main', ...selector.split(' > ').slice(-2)],
  rect,
})
const style = (property, reference, target, category = 'appearance', visual = true) => ({
  property,
  reference,
  target,
  category,
  visual,
})

function report(record, clean) {
  const { ref, tgt, bands } = scene(record.viewport)
  const a = ref.at
  const b = clean ? ref.at : tgt.at
  const button = (r) =>
    element(
      'main > .hero > a.button',
      'a',
      r,
      '<a class="button button--primary" href="/start">Start free trial</a>',
      'Start free trial',
    )
  const title = (r) =>
    element(
      'main > .hero > h1',
      'h1',
      r,
      '<h1 class="hero__title">Simple pricing for teams & <script>alert(1)</script></h1>',
      'Simple pricing for teams',
    )
  const card = (r, i) =>
    element(
      `main > .plans > article:nth-child(${i + 1})`,
      'article',
      r,
      `<article class="card">\n  <h3>Plan ${i + 1}</h3>\n  <p>For small teams.</p>\n</article>`,
      `Plan ${i + 1}`,
    )
  const cause = (status, confidence, summary, evidence, more = {}) => ({
    status,
    confidence,
    summary,
    evidence,
    ...more,
  })
  const findings = [
    {
      id: 'f1',
      title: 'Button background is teal instead of blue',
      severity: 'high',
      category: 'color',
      regions: ['r1'],
      reference: button(a.button),
      target: button(b.button),
      matchConfidence: 0.98,
      styles: [
        style('background-color', 'rgb(37, 82, 204)', 'rgb(24, 128, 120)'),
        style('border-color', 'rgb(37, 82, 204)', 'rgb(24, 128, 120)', 'appearance', false),
      ],
      cause: cause(
        'confirmed',
        0.99,
        'The target sets --brand to a different color on .button--primary.',
        ['8,640 changed pixels are inside the button', 'Every other computed property is equal'],
        {
          selector: 'main > .hero > a.button',
          property: 'background-color',
          rules: [
            {
              selector: '.button--primary',
              property: 'background',
              value: 'var(--brand)',
              resolved: '#188078',
              active: true,
              source: CSS_URL,
              line: 212,
              column: 3,
            },
            {
              selector: '.button',
              property: 'background-color',
              value: '#eee',
              active: false,
              source: CSS_URL,
              line: 188,
              column: 3,
            },
          ],
          referenceRules: [
            {
              selector: '.button--primary',
              property: 'background',
              value: '#2552cc',
              active: true,
              source: 'https://reference.example/site.css',
              line: 96,
            },
          ],
          declaration: 'theme.min.css:212 .button--primary { background: var(--brand) }',
        },
      ),
      fix: {
        selector: '.button--primary',
        declarations: [{ property: 'background-color', value: '#2552cc', previous: 'rgb(24, 128, 120)' }],
        css: '.button--primary {\n  background-color: #2552cc;\n}',
        verification: {
          status: 'resolved',
          css: '.button--primary {\n  background-color: #2552cc;\n}',
          beforePixels: 8640,
          afterPixels: 0,
          pageBefore: 412890,
          pageAfter: 404250,
          improvement: 1,
          restored: true,
          verifiedAt: record.createdAt,
        },
      },
      cascaded: 0,
      changedPixels: 8640,
    },
    {
      id: 'f2',
      title: 'Banner is only in the target',
      severity: 'high',
      category: 'extra',
      regions: ['r2'],
      target: element(
        'body > .promo-banner',
        'div',
        b.banner ?? a.title,
        '<div class="promo-banner" role="note">Two months free on yearly plans</div>',
        'Two months free on yearly plans',
      ),
      matchConfidence: 0,
      styles: [],
      cause: cause(
        'probable',
        0.9,
        'The element has no counterpart in the reference and moves the page down by 120 px.',
        ['Height 120 px', '214 elements moved by the same distance'],
      ),
      fix: {
        selector: '.promo-banner',
        declarations: [{ property: 'display', value: 'none', previous: 'block' }],
        css: '.promo-banner {\n  display: none;\n}',
        note: 'Remove the element from the template when it is not needed.',
      },
      cascaded: 214,
      changedPixels: 172800,
    },
    {
      id: 'f3',
      title: 'Card grid gap is 16px instead of 24px',
      severity: 'medium',
      category: 'spacing',
      regions: ['r3'],
      reference: card(a.cards[1], 1),
      target: card(b.cards[1], 1),
      matchConfidence: 0.94,
      styles: [
        style('column-gap', '24px', '16px', 'layout'),
        style('width', `${Math.round(a.cards[1].w)}px`, `${Math.round(b.cards[1].w)}px`, 'layout'),
      ],
      offset: { x: -2.7, y: 0, w: 5.3, h: 0 },
      cause: cause(
        'probable',
        0.82,
        'The grid container of the cards has a smaller column gap.',
        ['Every card is 5.3 px wider', 'The gap between two cards is 16 px, 24 px in the reference'],
        {
          selector: 'main > .plans',
          property: 'column-gap',
          rules: [
            {
              selector: '.plans',
              property: 'gap',
              value: '24px 16px',
              active: true,
              media: '(min-width: 1024px)',
              source: CSS_URL,
              line: 340,
            },
          ],
        },
      ),
      fix: {
        selector: '.plans',
        media: '(min-width: 1024px)',
        declarations: [{ property: 'column-gap', value: '24px', previous: '16px' }],
        css: '@media (min-width: 1024px) {\n  .plans {\n    column-gap: 24px;\n  }\n}',
        verification: {
          status: 'improved',
          css: '@media (min-width: 1024px) {\n  .plans {\n    column-gap: 24px;\n  }\n}',
          beforePixels: 48210,
          afterPixels: 1904,
          pageBefore: 412890,
          pageAfter: 366584,
          improvement: 0.96,
          restored: true,
          verifiedAt: record.createdAt,
        },
      },
      occurrences: a.cards
        .slice(2, 9)
        .map((r, i) => ({ reference: card(r, i + 2), target: card(b.cards[i + 2], i + 2) })),
      cascaded: 36,
      changedPixels: 48210,
    },
    {
      id: 'f4',
      title: 'Heading font size is 44px instead of 48px',
      severity: 'medium',
      category: 'typography',
      regions: ['r4'],
      reference: title(a.title),
      target: title(b.title),
      matchConfidence: 0.97,
      styles: [
        style('font-size', '48px', '44px', 'typography'),
        style(
          'font-family',
          '"Inter Display", "Helvetica Neue", Arial, sans-serif',
          '"Helvetica Neue", Arial, sans-serif',
          'typography',
        ),
        style('box-shadow', 'none', 'rgba(0, 0, 0, 0.2) 0px 1px 2px 0px'),
      ],
      cause: cause(
        'probable',
        0.71,
        'The heading uses a smaller step of the type scale.',
        ['Text is equal', 'Line boxes are 4 px shorter'],
        { property: 'font-size' },
      ),
      fix: {
        selector: '.hero__title',
        declarations: [{ property: 'font-size', value: '48px', previous: '44px' }],
        css: '.hero__title {\n  font-size: 48px;\n}',
      },
      cascaded: 3,
      changedPixels: 9120,
    },
    {
      id: 'f5',
      title: 'Quote section is missing in the target',
      severity: 'medium',
      category: 'missing',
      regions: ['r5'],
      reference: element(
        'main > section.quote',
        'section',
        a.quote,
        '<section class="quote"><blockquote>It paid for itself in a week.</blockquote></section>',
        'It paid for itself in a week.',
      ),
      matchConfidence: 0,
      styles: [],
      cause: cause('unexplained', 0, 'No element of the target corresponds to this one.', []),
      cascaded: 0,
      changedPixels: 161280,
    },
    {
      id: 'f6',
      title: 'Pixels differ in the footer',
      severity: 'low',
      category: 'unknown',
      regions: ['r6'],
      matchConfidence: 0,
      styles: [],
      cause: cause('unexplained', 0, 'No CSS difference accounts for these pixels.', [
        'Mean color distance 0.03',
      ]),
      cascaded: 0,
      changedPixels: 2210,
    },
  ]
  const side = (url, s, name) => ({
    url,
    finalUrl: name === 'target' ? `${url}/` : url,
    title: 'Pricing',
    capturedAt: record.createdAt,
    width: s.picture.width,
    height: s.picture.height,
  })
  const summary = {
    similarity: clean ? 1 : 0.9427,
    rawSimilarity: clean ? 1 : 0.6134,
    changedPixels: clean ? 0 : 412890,
    rawChangedPixels: clean ? 0 : 2610044,
    comparedPixels: ref.picture.width * ref.picture.height,
    ignoredPixels: 0,
    regions: clean ? 0 : 6,
    findings: clean ? 0 : findings.length,
    bySeverity: clean ? {} : { high: 2, medium: 3, low: 1 },
    matchedElements: clean ? 0 : 61,
    unmatchedReference: clean ? 0 : 2,
    unmatchedTarget: clean ? 0 : 1,
    implementationOnly: clean ? 0 : 2,
    identical: clean,
  }
  return {
    schemaVersion: '1.0',
    tool: 'piper dev',
    id: record.id,
    group: record.group,
    createdAt: record.createdAt,
    durationMs: 14320,
    browser: 'Chrome/143.0.0.0',
    options: {
      viewport: record.viewport,
      colorScheme: 'light',
      waitUntil: 'networkidle',
      waitExtra: 3e8,
      navTimeout: 45e9,
      timeout: 300e9,
      scroll: true,
      threshold: 0.1,
      antiAliasing: true,
      minRegionArea: 4,
      verify: false,
      maxVerify: 12,
    },
    reference: side(record.reference, ref, 'reference'),
    target: side(record.target, clean ? ref : tgt, clean ? 'reference' : 'target'),
    summary,
    findings: clean ? null : findings,
    combinedFix: record.verified
      ? {
          css: `${findings[0].fix.css}\n${findings[2].fix.css}`,
          findings: ['f1', 'f3'],
          beforePixels: 412890,
          afterPixels: 355944,
        }
      : undefined,
    regions: clean
      ? null
      : [
          { id: 'r1', reference: a.button, target: b.button, changedPixels: 8640, meanDelta: 0.4 },
          { id: 'r2', target: b.banner, changedPixels: 172800, meanDelta: 0.3 },
          { id: 'r3', reference: a.cards[1], target: b.cards[1], changedPixels: 48210, meanDelta: 0.2 },
          {
            id: 'r4',
            reference: a.title,
            target: b.title,
            changedPixels: 9120,
            meanDelta: 0.5,
            shift: { x: 0, y: 4, residual: 0.21 },
          },
          { id: 'r5', reference: a.quote, changedPixels: 161280, meanDelta: 0.3 },
          {
            id: 'r6',
            reference: { ...a.footer, h: 160 },
            target: { ...b.footer, h: 160 },
            changedPixels: 2210,
            meanDelta: 0.03,
          },
        ],
    bands: clean ? [{ referenceY: 0, targetY: 0, h: ref.height }] : bands,
    unmatched: clean
      ? null
      : [
          { side: 'reference', element: findings[4].reference },
          {
            side: 'reference',
            element: element(
              'main > section.quote > blockquote',
              'blockquote',
              { ...a.quote, x: a.quote.x + 40, y: a.quote.y + 60, w: 400, h: 80 },
              '<blockquote>It paid for itself in a week.</blockquote>',
              'It paid for itself in a week.',
            ),
          },
          { side: 'target', element: findings[1].target },
        ],
    implementation: clean
      ? null
      : [
          {
            kind: 'tag',
            summary: 'The button is a <button> in the target and an <a> in the reference',
            reference: button(a.button),
            target: button(b.button),
          },
          {
            kind: 'style',
            summary: 'The heading sets a letter spacing that has no effect',
            reference: title(a.title),
            target: title(b.title),
            styles: [style('letter-spacing', 'normal', '0px', 'typography', false)],
          },
        ],
    ignored: null,
    warnings: clean ? null : ['The target kept 1 request open; the capture did not wait for it.'],
  }
}

// Server ---------------------------------------------------------------------

let counter = 0
const minutesAgo = (n) => new Date(Date.now() - n * 60_000).toISOString()
const records = []
const projects = [
  {
    id: 'p1',
    name: 'Pricing page',
    reference: REFERENCE,
    target: TARGET,
    options: { viewport: MOBILE, colorScheme: 'dark', threshold: 0.2 },
    createdAt: minutesAgo(3000),
  },
]
function add(status, viewport, minutes, group, more = {}) {
  const record = {
    id: `c${++counter}`,
    group,
    reference: REFERENCE,
    target: TARGET,
    viewport,
    status,
    stage: '',
    createdAt: minutesAgo(minutes),
    ...more,
  }
  records.unshift(record)
  if (status === 'done') record.summary = report(record, record.clean).summary
  return record
}
add('failed', DESKTOP, 2900, 'g0', {
  stage: 'capturing',
  error: 'open target: https://target.example/pricing: net::ERR_NAME_NOT_RESOLVED',
})
add('cancelled', MOBILE, 1500, 'g9')
add('done', DESKTOP, 95, 'g1', { clean: true })
add('done', DESKTOP, 12, 'g2')
add('done', MOBILE, 12, 'g2')

const STAGES = ['capturing', 'capturing', 'comparing', 'analyzing', 'verifying']
function run(record) {
  let step = 0
  const timer = setInterval(() => {
    if (record.status === 'cancelled') return clearInterval(timer)
    if (step < STAGES.length) return Object.assign(record, { status: 'running', stage: STAGES[step++] })
    clearInterval(timer)
    Object.assign(record, { status: 'done', stage: '', finishedAt: new Date().toISOString() })
    record.summary = report(record, false).summary
  }, 1500)
}

const TYPES = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript',
  '.css': 'text/css',
  '.svg': 'image/svg+xml',
}

const server = createServer(async (request, response) => {
  const url = new URL(request.url, 'http://localhost')
  const path = url.pathname
  const send = (status, body, headers = {}) => {
    const raw = Buffer.isBuffer(body)
    response.writeHead(status, { 'Content-Type': 'application/json', ...headers })
    response.end(body === undefined ? undefined : raw ? body : JSON.stringify(body))
  }
  const chunks = []
  for await (const chunk of request) chunks.push(chunk)
  const body = chunks.length ? JSON.parse(Buffer.concat(chunks).toString()) : {}
  const key = `${request.method} ${path}`

  if (DIST && !path.startsWith('/api/')) {
    const file = join(DIST, normalize(path))
    const found = path !== '/' && existsSync(file) ? file : join(DIST, 'index.html')
    return send(200, readFileSync(found), {
      'Content-Type': TYPES[extname(found)] ?? 'application/octet-stream',
      'Content-Security-Policy':
        "default-src 'self'; base-uri 'none'; frame-ancestors 'none'; object-src 'none'",
    })
  }
  if (key === 'GET /api/health')
    return send(200, { version: 'dev', chromium: '/usr/bin/chromium', authRequired: !!TOKEN })
  if (key === 'POST /api/session') {
    if (body.token !== TOKEN) return send(401, { error: 'wrong token' })
    return send(200, {}, { 'Set-Cookie': 'piper_mock=1; HttpOnly; SameSite=Strict; Path=/' })
  }
  if (TOKEN && !request.headers.cookie?.includes('piper_mock=1'))
    return send(401, { error: 'token required' })
  if (key === 'GET /api/projects') return send(200, { projects })
  if (key === 'POST /api/projects') {
    const project = { ...body, id: `p${Date.now()}`, createdAt: new Date().toISOString() }
    projects.unshift(project)
    return send(200, project)
  }
  if (path.startsWith('/api/projects/')) {
    projects.splice(
      projects.findIndex((p) => p.id === path.split('/')[3]),
      1,
    )
    return send(204)
  }
  if (key === 'GET /api/comparisons')
    return send(200, { comparisons: records.slice(0, Number(url.searchParams.get('limit') ?? 50)) })
  if (key === 'POST /api/comparisons') {
    const group = `g${Date.now()}`
    const created = body.viewports.map((v) =>
      add('queued', v, 0, group, { reference: body.reference, target: body.target }),
    )
    created.forEach(run)
    return send(202, { group, comparisons: created })
  }
  const [, , , id, action, name, verb] = path.split('/')
  const record = records.find((r) => r.id === id)
  if (!record) return send(404, { error: 'This comparison does not exist.' })
  if (request.method === 'DELETE') {
    records.splice(records.indexOf(record), 1)
    return send(204)
  }
  if (action === 'cancel') {
    const verifying = record.stage === 'verifying'
    Object.assign(
      record,
      verifying ? { stage: '', error: 'the verification was cancelled' } : { status: 'cancelled' },
    )
    return send(200, record)
  }
  if (action === 'verify') {
    record.stage = 'verifying'
    record.error = undefined
    setTimeout(() => {
      if (record.stage === 'verifying') Object.assign(record, { stage: '', verified: true })
    }, 5000)
    return send(202, record)
  }
  if (action === 'report')
    return record.status === 'done'
      ? send(200, report(record, record.clean))
      : send(409, { error: 'still running' })
  if (action === 'artifacts') {
    const images = scene(record.viewport).images
    const image = images[record.clean && name === 'target.png' ? 'reference.png' : name]
    return image ? send(200, image, { 'Content-Type': 'image/png' }) : send(404, { error: 'not found' })
  }
  if (action === 'export')
    return send(200, report(record, record.clean), { 'Content-Disposition': 'attachment' })
  if (verb === 'verify') {
    const before = report(record, false).findings.find((f) => f.id === name)
    await new Promise((resolve) => setTimeout(resolve, 1500))
    const css = body.css ?? before.fix?.css ?? ''
    return send(200, {
      status: 'improved',
      css,
      beforePixels: before.changedPixels,
      afterPixels: 312,
      pageBefore: 412890,
      pageAfter: 412890 - before.changedPixels + 312,
      improvement: 0.97,
      restored: true,
      verifiedAt: new Date().toISOString(),
    })
  }
  if (!action) return send(200, record)
  return send(404, { error: 'not found' })
})

server.listen(PORT, '127.0.0.1', () => console.log(`Mock API on http://127.0.0.1:${PORT}`))
