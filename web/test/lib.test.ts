import { describe, expect, it } from 'vitest'
import { buildAxis, fromAxis, mapY, rectToAxis, slicesOf, toAxis } from '../src/lib/bands'
import { applyFilters, countFilters, neighbour, NO_FILTERS } from '../src/lib/filters'
import {
  buildRequest,
  DESKTOP,
  EMPTY_FORM,
  formFrom,
  MOBILE,
  parseCookies,
  parseHeaders,
  parseUrl,
  parseViewport,
} from '../src/lib/form'
import { findColor, formatSimilarity } from '../src/lib/format'
import { parseRoute } from '../src/lib/router'
import { fitZoom, pageOffset, sliderGeometry, stepZoom, wheelZoom, zoomAround } from '../src/lib/zoom'
import { FINDINGS } from './fixtures'

import { tokenize } from '../src/lib/css'
import { formatChange, shortSelector, shortStep } from '../src/lib/format'
import { fitLabels, stepZoomValue, zoomStep } from '../src/workspace/labels'

describe('bands', () => {
  // 100 shared, 50 only in the target, 200 shared, 80 only in the reference, 20 shared.
  const bands = [
    { referenceY: 0, targetY: 0, h: 100 },
    { referenceY: -1, targetY: 100, h: 50 },
    { referenceY: 100, targetY: 150, h: 200 },
    { referenceY: 300, targetY: -1, h: 80 },
    { referenceY: 380, targetY: 350, h: 20 },
  ]
  const axis = buildAxis(bands, 400, 370)

  it('gives equal content the same position', () => {
    expect(axis.height).toBe(450)
    expect(toAxis(axis, 'reference', 150)).toBe(200)
    expect(toAxis(axis, 'target', 200)).toBe(200)
    expect(mapY(axis, 'reference', 'target', 150)).toBe(200)
    expect(mapY(axis, 'target', 'reference', 355)).toBe(385)
  })
  it('maps content of one side to the place where the gap opens', () => {
    expect(mapY(axis, 'target', 'reference', 120)).toBe(100)
    expect(mapY(axis, 'reference', 'target', 340)).toBe(350)
    expect(fromAxis(axis, 'reference', 125)).toBe(100)
  })
  it('cuts an image only at gaps', () => {
    expect(slicesOf(axis, 'reference')).toEqual([
      { y: 0, h: 100, source: 0 },
      { y: 100, h: 50, source: -1 },
      { y: 150, h: 300, source: 100 },
    ])
    expect(slicesOf(axis, 'target')).toEqual([
      { y: 0, h: 350, source: 0 },
      { y: 350, h: 80, source: -1 },
      { y: 430, h: 20, source: 350 },
    ])
  })
  it('stretches a rectangle over a gap, not into the one after it', () => {
    expect(rectToAxis(axis, 'reference', { x: 5, y: 80, w: 10, h: 40 })).toMatchObject({ y: 80 })
    expect(rectToAxis(axis, 'reference', { x: 5, y: 80, w: 10, h: 40 }).h).toBeCloseTo(90)
    expect(rectToAxis(axis, 'reference', { x: 5, y: 80, w: 10, h: 20 }).h).toBeCloseTo(20)
  })
  it('works without bands and with a taller page', () => {
    const plain = buildAxis([], 100, 160)
    expect(plain.height).toBe(160)
    expect(slicesOf(plain, 'reference').at(-1)).toEqual({ y: 100, h: 60, source: -1 })
  })
  it('fills holes and drops overlaps', () => {
    const odd = buildAxis(
      [
        { referenceY: 10, targetY: 0, h: 50 },
        { referenceY: 40, targetY: 30, h: 40 },
      ],
      80,
      70,
    )
    expect(odd.strips.reduce((sum, s) => sum + (s.reference >= 0 ? s.h : 0), 0)).toBe(80)
    expect(odd.strips.reduce((sum, s) => sum + (s.target >= 0 ? s.h : 0), 0)).toBe(70)
  })
})

describe('zoom', () => {
  it('fits the width and never enlarges', () => {
    expect(fitZoom(720, 1440)).toBe(0.5)
    expect(fitZoom(720, 390)).toBe(1)
    expect(fitZoom(0, 390)).toBe(1)
  })
  it('steps through the scale', () => {
    expect(stepZoom(0.4, 1)).toBe(0.5)
    expect(stepZoom(1, -1)).toBe(0.75)
    expect(stepZoom(8, 1)).toBe(8)
  })
  it('keeps the point under the pointer', () => {
    const before = { scrollLeft: 0, scrollTop: 300, x: 200, y: 100, paneWidth: 700, pageWidth: 1400 }
    const next = zoomAround({ ...before, from: 0.5, to: 1 })
    expect((next.left + 200) / 1).toBe(200 / 0.5)
    expect((next.top + 100) / 1).toBe((300 + 100) / 0.5)
  })
  it('zooms in when the wheel goes up', () => {
    expect(wheelZoom(1, -100, 0)).toBeGreaterThan(1)
    expect(wheelZoom(1, 3, 1)).toBeLessThan(1)
  })
  it('keeps the slider on the visible part of the page', () => {
    expect(pageOffset(800, 400, 1)).toBe(200)
    expect(sliderGeometry(0.5, 800, 400, 1, 0)).toEqual({ handle: 400, clip: 200 })
    expect(sliderGeometry(0.5, 800, 1600, 1, 300)).toEqual({ handle: 400, clip: 700 })
  })
})

describe('filters', () => {
  it('combines search, severity and category', () => {
    const ids = (f: object) => applyFilters(FINDINGS, { ...NO_FILTERS, ...f }).map((x) => x.id)
    expect(ids({})).toEqual(['f1', 'f2', 'f3'])
    expect(ids({ severities: ['high'] })).toEqual(['f1', 'f3'])
    expect(ids({ severities: ['high'], category: 'extra' })).toEqual(['f3'])
    expect(ids({ query: 'BACKGROUND-color' })).toEqual(['f1'])
    expect(ids({ query: '.banner target' })).toEqual(['f3'])
  })
  it('keeps the findings whose fix can be used', () => {
    const fix = (css: string, safe: boolean) => ({
      selector: 'p',
      css,
      declarations: [],
      scope: { matches: 1, affected: 1, safe },
    })
    const list = [
      { ...FINDINGS[0], id: 'safe', fix: fix('p {}', true) },
      { ...FINDINGS[0], id: 'unsafe', fix: fix('p {}', false) },
      { ...FINDINGS[0], id: 'none', fix: undefined },
    ] as unknown as typeof FINDINGS
    expect(applyFilters(list, { ...NO_FILTERS, fixable: true }).map((f) => f.id)).toEqual(['safe'])
    expect(countFilters(list, NO_FILTERS).fixable).toBe(1)
    expect(countFilters(list, { ...NO_FILTERS, fixable: true }).allCategories).toBe(1)
  })
  it('counts what a click would show', () => {
    const counts = countFilters(FINDINGS, { ...NO_FILTERS, severities: ['high'] })
    expect(counts.severities).toMatchObject({ high: 2, medium: 1 })
    expect(counts.categories).toMatchObject({ color: 1, typography: 0, extra: 1 })
    expect(counts.allCategories).toBe(2)
  })
  it('moves through the list and wraps', () => {
    expect(neighbour(['a', 'b'], null, 1)).toBe('a')
    expect(neighbour(['a', 'b'], null, -1)).toBe('b')
    expect(neighbour(['a', 'b'], 'b', 1)).toBe('a')
    expect(neighbour([], 'b', 1)).toBeNull()
  })
})

describe('form', () => {
  it('reads viewports, URLs, headers and cookies', () => {
    expect(parseViewport('1280x800')).toMatchObject({ name: '1280x800', dpr: 1 })
    expect(parseViewport(' 390 × 844 @3 ')).toMatchObject({ width: 390, height: 844, dpr: 3 })
    expect(parseViewport('10x10')).toBeNull()
    expect(parseViewport('wide')).toBeNull()
    expect(parseUrl('reference.example/a')).toBe('https://reference.example/a')
    expect(parseUrl('localhost:3000')).toBe('http://localhost:3000/')
    expect(parseUrl('javascript:alert(1)')).toBeNull()
    expect(parseUrl('ftp://reference.example')).toBeNull()
    expect(parseHeaders('Authorization: Bearer a:b\n\nX-Test: 1')).toEqual({
      Authorization: 'Bearer a:b',
      'X-Test': '1',
    })
    expect(parseHeaders('nonsense')).toBeNull()
    expect(parseCookies('a=1; b=x=y')).toEqual([
      { name: 'a', value: '1' },
      { name: 'b', value: 'x=y' },
    ])
    expect(parseCookies('nonsense')).toBeNull()
  })
  it('sends durations in nanoseconds and credentials per side', () => {
    const { request } = buildRequest({
      ...EMPTY_FORM,
      reference: 'reference.example',
      target: 'target.example',
      mobile: true,
      waitExtra: '500',
      timeout: '60',
      targetHeaders: 'X-Key: k',
    })
    expect(request?.viewports).toEqual([DESKTOP, MOBILE])
    expect(request?.options).toMatchObject({ waitExtra: 500_000_000, timeout: 60_000_000_000 })
    expect(request?.credentials).toEqual({
      reference: undefined,
      target: { headers: { 'X-Key': 'k' }, cookies: [] },
    })
  })
  it('restores the form from options and keeps the hidden ones', () => {
    const form = formFrom(
      { reference: 'https://reference.example/', target: 'https://target.example/' },
      {
        viewport: MOBILE,
        timeout: 60e9,
        minRegionArea: 9,
      },
    )
    expect(form).toMatchObject({ desktop: false, mobile: true, timeout: '60' })
    expect(buildRequest(form).request?.options.minRegionArea).toBe(9)
  })
})

describe('format and routes', () => {
  it('does not round a difference up to 100%', () => {
    expect(formatSimilarity(0.99999)).toBe('99.9%')
    expect(formatSimilarity(1)).toBe('100%')
  })
  it('finds a colour, never a URL', () => {
    expect(findColor('1px solid rgba(0, 0, 0, 0.2)')).toBe('rgba(0, 0, 0, 0.2)')
    expect(findColor('#2552cc')).toBe('#2552cc')
    expect(findColor('url(https://target.example/x.png)')).toBeNull()
  })
  it('parses routes', () => {
    expect(parseRoute('/')).toEqual({ name: 'home' })
    expect(parseRoute('/c/a%20b')).toEqual({ name: 'comparison', id: 'a b' })
    expect(parseRoute('/c/%')).toEqual({ name: 'not-found' })
    expect(parseRoute('/x')).toEqual({ name: 'not-found' })
  })
})

describe('shortStep', () => {
  it('keeps the tag with its id, or else its first class', () => {
    expect(shortStep('body.home.page.wp-custom')).toBe('body.home')
    expect(shortStep('div.card.wide#main')).toBe('div#main')
    expect(shortStep('main')).toBe('main')
    expect(shortStep(String.raw`div.md\:flex.x`)).toBe(String.raw`div.md\:flex`)
  })
})

describe('labels', () => {
  const item = (id: string, x: number, y: number) => ({ id, text: id, rect: { x, y, w: 50, h: 50 } })

  it('leaves out a label that would cover an earlier one', () => {
    const items = [item('1', 0, 100), item('2', 30, 100), item('3', 0, 200)]
    expect([...fitLabels(items, 1)]).toEqual(['1', '2', '3'])
    expect([...fitLabels(items, 0.25)]).toEqual(['1', '3'])
  })

  it('never rounds the zoom up', () => {
    for (const z of [0.1, 0.25, 0.39, 1, 1.1, 4])
      expect(stepZoomValue(zoomStep(z))).toBeLessThanOrEqual(z + 1e-6)
  })
})

describe('tokenize', () => {
  const types = (css: string) => tokenize(css).map((t) => `${t.type}:${t.text.trim()}`)

  it('tells selectors, properties and values apart', () => {
    expect(
      types('@media (min-width: 1px) { a:hover { color: red; } }').filter((t) => !t.startsWith('space')),
    ).toEqual([
      'at:@media (min-width: 1px)',
      'punctuation:{',
      'selector:a:hover',
      'punctuation:{',
      'property:color',
      'punctuation::',
      'value:red',
      'punctuation:;',
      'punctuation:}',
      'punctuation:}',
    ])
  })

  it('never loses or changes a character', () => {
    for (const css of [
      'a { background: url(data:image/png;base64,x) }',
      '/* } */ a{content:";}"}',
      'a { b: "unclosed ; }',
      '/* unclosed { a',
      '}}{{;;:(((',
      '.md\\:x\\{ > b:not(.c;d) { }',
      '<img src=x onerror=alert(1)>',
      '',
    ])
      expect(
        tokenize(css)
          .map((t) => t.text)
          .join(''),
      ).toBe(css)
  })
})

describe('formatChange', () => {
  it('never claims that everything is gone while something is left', () => {
    expect(formatChange(8640, 0)).toBe('−100%')
    expect(formatChange(100000, 1)).toBe('−99%')
    expect(formatChange(200, 100)).toBe('−50%')
    expect(formatChange(100, 150)).toBe('+50%')
    expect(formatChange(5, 5)).toBe('0%')
    expect(formatChange(0, 12)).toBe('+12')
  })
  it('shortens a selector to its last element', () => {
    expect(shortSelector('body.a.b > main > div.card.wide:nth-of-type(2)')).toBe('div.card')
  })
})
