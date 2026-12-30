import { act, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { App } from '../src/App'
import type { CreateRequest } from '../src/api/types'
import { MOBILE } from '../src/lib/form'
import { violations } from './axe'
import { FINDINGS, record, REFERENCE, report, TARGET } from './fixtures'
import { HEALTH, serve } from './server'
import { media } from './setup'

const home = {
  'GET /api/health': HEALTH,
  'GET /api/projects': { projects: null },
  'GET /api/comparisons': { comparisons: [] },
}
const done = (data = report()) => ({
  ...home,
  'GET /api/comparisons': { comparisons: [record('c1')] },
  'GET /api/comparisons/c1': record('c1'),
  'GET /api/comparisons/c1/report': data,
})
const open = (path: string) => {
  history.replaceState(null, '', path)
  return render(<App />)
}
const list = () => screen.findByRole('list', { name: 'Differences' })
const rows = async () => within(await list()).getAllByRole('button')

/** Switches the left panel through its menu. */
async function showList(user: ReturnType<typeof userEvent.setup>, from: RegExp, to: RegExp) {
  await user.click(await screen.findByRole('button', { name: from }))
  await user.click(await screen.findByRole('menuitemradio', { name: to }))
}
async function more(user: ReturnType<typeof userEvent.setup>, ...path: (string | RegExp)[]) {
  await user.click(await screen.findByRole('button', { name: 'More' }))
  for (const name of path) {
    const item = await screen.findByText(name, { selector: '[role^="menuitem"], [role^="menuitem"] *' })
    // By keyboard: without layout, moving the pointer into a submenu closes it.
    act(() => item.closest<HTMLElement>('[role^="menuitem"]')!.focus())
    await user.keyboard('{Enter}')
  }
}

describe('home', () => {
  it('validates, then creates one comparison per viewport', async () => {
    const user = userEvent.setup()
    const calls = serve({
      ...home,
      'POST /api/comparisons': { group: 'g1', comparisons: [record('c1', { status: 'queued' })] },
      'GET /api/comparisons/c1': record('c1', { status: 'queued' }),
    })
    open('/')
    await screen.findByText('None yet.')
    await user.click(screen.getByRole('button', { name: 'Compare' }))
    expect(screen.getAllByText('Enter an http or https URL.')).toHaveLength(2)
    expect(calls.some((c) => c.method === 'POST')).toBe(false)

    await user.type(screen.getByLabelText('Reference URL'), 'reference.example')
    await user.type(screen.getByLabelText('Target URL'), TARGET)
    await user.click(screen.getByRole('checkbox', { name: /Mobile/ }))
    await user.type(screen.getByLabelText(/Custom viewport/), '1280x800@2{Enter}')
    await user.click(screen.getByRole('button', { name: 'Compare' }))
    await waitFor(() => expect(location.pathname).toBe('/c/c1'))
    const body = calls.find((c) => c.method === 'POST')?.body as CreateRequest
    expect(body.reference).toBe(REFERENCE)
    expect(body.options.verify).toBe(false)
    expect(body.viewports.map((v) => v.name)).toEqual(['desktop', 'mobile', '1280x800'])
  })

  it('lists comparisons and deletes on the second click', async () => {
    const user = userEvent.setup()
    const calls = serve({
      ...home,
      'GET /api/comparisons': { comparisons: [record('c1', { summary: report().summary }), record('c2')] },
      'DELETE /api/comparisons/c1': new Response(null, { status: 204 }),
    })
    open('/')
    const table = await screen.findByRole('table')
    expect(within(table).getByText('99.9%')).toBeInTheDocument()
    expect(await violations()).toEqual([])
    const button = within(table).getAllByRole('button', { name: /^Delete/ })[0]!
    await user.click(button)
    expect(calls.some((c) => c.method === 'DELETE')).toBe(false)
    await user.click(button)
    await waitFor(() => expect(within(table).getAllByRole('row')).toHaveLength(2))
  })

  it('fills the form from a project', async () => {
    const user = userEvent.setup()
    serve({
      ...home,
      'GET /api/projects': {
        projects: [
          {
            id: 'p1',
            name: 'Site',
            reference: REFERENCE,
            target: TARGET,
            options: { viewport: MOBILE },
            createdAt: '',
          },
        ],
      },
    })
    open('/')
    await user.selectOptions(await screen.findByLabelText('Project'), 'Site')
    expect(screen.getByLabelText('Target URL')).toHaveValue(TARGET)
    expect(screen.getByRole('checkbox', { name: /Desktop/ })).not.toBeChecked()
    expect(screen.getByRole('checkbox', { name: /Mobile/ })).toBeChecked()
  })

  it('asks for the token after a 401', async () => {
    const user = userEvent.setup()
    let open_ = false
    const locked = () =>
      open_ ? { comparisons: [] } : Response.json({ error: 'token required' }, { status: 401 })
    serve({
      ...home,
      'GET /api/health': { ...HEALTH, authRequired: true },
      'GET /api/comparisons': locked,
      'POST /api/session': ({ body }: { body: unknown }) => {
        if ((body as { token: string }).token !== 'secret')
          return Response.json({ error: 'no' }, { status: 401 })
        open_ = true
        return {}
      },
    })
    open('/')
    const field = await screen.findByLabelText('Token')
    expect(await violations()).toEqual([])
    await user.type(field, 'wrong{Enter}')
    expect(await screen.findByText('This token is not valid.')).toBeInTheDocument()
    await user.clear(field)
    await user.type(field, 'secret{Enter}')
    expect(await screen.findByText('None yet.')).toBeInTheDocument()
  })
})

describe('progress', () => {
  it('shows the stage and cancels', async () => {
    const user = userEvent.setup()
    serve({
      ...home,
      'GET /api/comparisons/c1': record('c1', { status: 'running', stage: 'comparing' }),
      'POST /api/comparisons/c1/cancel': record('c1', { status: 'cancelled' }),
    })
    open('/c/c1')
    expect(await screen.findByRole('heading', { name: 'Comparing' })).toBeInTheDocument()
    expect(screen.getAllByRole('listitem').find((i) => i.getAttribute('aria-current'))).toHaveTextContent(
      'Comparing pixels',
    )
    expect(await violations()).toEqual([])
    await user.click(screen.getByRole('button', { name: 'Cancel' }))
    expect(await screen.findByRole('heading', { name: 'Comparison cancelled' })).toBeInTheDocument()
  })

  it('shows why it failed and offers the pair again', async () => {
    const user = userEvent.setup()
    serve({
      ...home,
      'GET /api/comparisons/c1': record('c1', { status: 'failed', error: 'timeout after 45s' }),
    })
    open('/c/c1')
    expect(await screen.findByRole('alert')).toHaveTextContent('timeout after 45s')
    await user.click(screen.getByRole('button', { name: 'Edit and run again' }))
    expect(await screen.findByLabelText('Reference URL')).toHaveValue(REFERENCE)
  })
})

describe('workspace', () => {
  it('has no accessibility violations, with and without a selection', async () => {
    serve(done())
    open('/c/c1?f=f1')
    await list()
    expect(await screen.findByRole('complementary', { name: 'Inspector' })).toBeInTheDocument()
    expect(await violations()).toEqual([])
  })

  it('selects from the list, a box, the keys and the URL', async () => {
    const user = userEvent.setup()
    serve(done())
    open('/c/c1?f=f2')
    const inspector = await screen.findByRole('complementary', { name: 'Inspector' })
    expect(within(inspector).getByRole('heading', { level: 2 })).toHaveTextContent('Heading is smaller')

    await user.click((await rows())[0]!)
    expect(location.search).toBe('?f=f1')
    await user.keyboard('bb')
    await user.click(screen.getByRole('button', { name: '3. Banner is only in the target, on the target' }))
    expect(location.search).toBe('?f=f3')
    await user.click(document.body)
    await user.keyboard('n')
    expect(location.search).toBe('?f=f1')
    await user.keyboard('k')
    expect(location.search).toBe('?f=f3')
    await user.keyboard('{Escape}')
    expect(location.search).toBe('')
    expect(screen.queryByRole('complementary', { name: 'Inspector' })).not.toBeInTheDocument()
  })

  it('places boxes of both sides on the shared axis', async () => {
    serve(done())
    open('/c/c1')
    await list()
    await userEvent.keyboard('bb')
    const y = (name: string) => screen.getByRole('button', { name }).style.getPropertyValue('--y')
    // 100 px were inserted in the target above: 300 in the reference is 400 in the target.
    expect(y('1. Button is teal instead of blue, on the reference')).toBe('400')
    expect(y('1. Button is teal instead of blue, on the target')).toBe('400')
  })

  it('copies the scroll offset to the other side', async () => {
    serve(done())
    open('/c/c1')
    await list()
    const a = screen.getByRole('region', { name: 'Reference canvas' })
    const b = screen.getByRole('region', { name: 'Target canvas' })
    a.scrollTop = 240
    a.dispatchEvent(new Event('scroll'))
    expect(b.scrollTop).toBe(240)
    b.dispatchEvent(new Event('scroll'))
    b.scrollTop = 90
    b.dispatchEvent(new Event('scroll'))
    expect(a.scrollTop).toBe(90)
  })

  it('filters by text and severity', async () => {
    const user = userEvent.setup()
    serve(done())
    open('/c/c1')
    await list()
    await user.keyboard('/')
    await waitFor(() => expect(screen.getByRole('searchbox')).toHaveFocus())
    await user.keyboard('banner')
    expect(await rows()).toHaveLength(1)
    await user.keyboard('{Escape}')
    expect(await rows()).toHaveLength(3)
    await user.click(screen.getByRole('button', { name: 'Filter' }))
    await user.click(screen.getByRole('button', { name: 'Medium, 1' }))
    expect(await rows()).toHaveLength(1)
    await user.selectOptions(screen.getByLabelText('Category'), 'typography')
    await user.click(screen.getByRole('button', { name: 'High, 0' }))
    expect(await rows()).toHaveLength(1)
    expect(await violations()).toEqual([])
    await user.click(screen.getByRole('button', { name: 'Clear' }))
    expect(await rows()).toHaveLength(3)
  })

  it('changes view and zoom with the keys', async () => {
    const user = userEvent.setup()
    serve(done())
    open('/c/c1')
    await list()
    expect(screen.getByRole('button', { name: 'Zoom 50%. Set to 100%' })).toBeInTheDocument()
    await user.keyboard('0')
    expect(screen.getByRole('button', { name: 'Zoom 100%. Fit to width' })).toBeInTheDocument()
    await user.keyboard('+')
    expect(screen.getByRole('button', { name: 'Zoom 150%. Set to 100%' })).toBeInTheDocument()
    await user.keyboard('2')
    const slider = screen.getByRole('slider')
    act(() => slider.focus())
    await user.keyboard('{ArrowRight}')
    expect(slider).toHaveAttribute('aria-valuenow', '52')
    await user.keyboard('{Home}')
    expect(slider).toHaveAttribute('aria-valuenow', '0')
    expect(await violations()).toEqual([])
    await user.keyboard('4')
    expect(screen.getByRole('img', { name: 'Reference with the changed pixels in red' })).toBeInTheDocument()
  })

  it('shows captured text as text', async () => {
    serve(done())
    const { container } = open('/c/c1?f=f2')
    await list()
    expect(screen.getAllByText('Heading is smaller <img src=x onerror=alert(1)>').length).toBeGreaterThan(0)
    expect(container.querySelector('img[src="x"]')).toBeNull()
  })

  it('shows the measured result and verifies edited CSS', async () => {
    const user = userEvent.setup()
    const verification = {
      ...FINDINGS[0]!.fix!.verification!,
      status: 'improved',
      beforePixels: 1200,
      afterPixels: 30,
    }
    const calls = serve({
      ...done(),
      'POST /api/comparisons/c1/findings/f2/verify': ({ body }: { body: unknown }) => ({
        ...verification,
        css: (body as { css: string }).css,
      }),
    })
    open('/c/c1?f=f1')
    const inspector = await screen.findByRole('complementary', { name: 'Inspector' })
    expect(inspector).toHaveTextContent('Changed pixels before: 8,640 → , after: 0')
    expect(inspector).toHaveTextContent('−100%')
    expect(inspector).not.toHaveTextContent('theme.css:212')
    await user.click(within(inspector).getByRole('button', { name: /^Matched rules/ }))
    expect(inspector).toHaveTextContent('theme.css:212')
    await user.click(document.body)
    await user.keyboard('n')
    const css = screen.getByLabelText('CSS to verify')
    await user.clear(css)
    await user.type(css, 'h1 {{ color: red }')
    await user.click(screen.getByRole('button', { name: 'Verify fix' }))
    expect(await screen.findByText('Improved')).toBeInTheDocument()
    expect(calls.find((c) => c.path.endsWith('/verify'))?.body).toEqual({ css: 'h1 { color: red }' })
  })

  it('verifies the whole report, can cancel, and loads the result', async () => {
    const user = userEvent.setup()
    let stage = ''
    let after: ReturnType<typeof report> = report()
    const calls = serve({
      ...done(),
      'GET /api/comparisons/c1': () => record('c1', { stage }),
      'GET /api/comparisons/c1/report': () => after,
      'POST /api/comparisons/c1/verify': () => {
        stage = 'verifying'
        return Response.json(record('c1', { stage }), { status: 202 })
      },
      'POST /api/comparisons/c1/cancel': () => {
        stage = ''
        return record('c1', { stage })
      },
    })
    open('/c/c1')
    await user.click(await screen.findByRole('button', { name: 'Verify fixes' }))
    await user.click(await screen.findByRole('button', { name: 'Cancel the verification' }))
    expect(calls.some((c) => c.path.endsWith('/cancel'))).toBe(true)

    await user.click(await screen.findByRole('button', { name: 'Verify fixes' }))
    await screen.findByRole('button', { name: 'Cancel the verification' })
    after = {
      ...report(),
      combinedFix: { css: 'a { color: red }', findings: ['f2', 'f1'], beforePixels: 20000, afterPixels: 40 },
    }
    stage = ''
    const combined = await screen.findByRole(
      'button',
      { name: /Combined fix.*2 findings/ },
      { timeout: 4000 },
    )
    expect(combined).toHaveTextContent('20,000 → 40 px')
    await user.click(combined)
    const inspector = screen.getByRole('complementary', { name: 'Inspector' })
    expect(inspector).toHaveTextContent('a { color: red }')
    expect(await violations()).toEqual([])
    await user.click(within(inspector).getByRole('button', { name: /Button is teal/ }))
    expect(location.search).toBe('?f=f1')
  })

  it('shows why a verification failed, as the server says it', async () => {
    const user = userEvent.setup()
    const text = 'the target changed since the comparison'
    serve({
      ...done(),
      'GET /api/comparisons/c1': record('c1', { error: text }),
      'POST /api/comparisons/c1/findings/f2/verify': Response.json({ error: 'busy <b>' }, { status: 409 }),
    })
    open('/c/c1?f=f2')
    expect(await screen.findByRole('alert')).toHaveTextContent(text)
    await user.click(screen.getByRole('button', { name: 'Dismiss' }))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Verify fix' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('busy <b>')
  })

  it('shows alternatives and what was measured on the regions', async () => {
    const user = userEvent.setup()
    const data = report('c1', [
      {
        ...FINDINGS[1]!,
        regions: ['r1'],
        alternatives: [{ selector: 'h1', declarations: [], css: 'h1 { zoom: 2 }' }, FINDINGS[0]!.fix!],
      },
    ])
    data.regions = [
      { id: 'r1', changedPixels: 9, meanDelta: 0.1, shift: { x: 0, y: 12, residual: 0.03 }, soft: true },
    ]
    serve(done(data))
    open('/c/c1?f=f2')
    const inspector = await screen.findByRole('complementary', { name: 'Inspector' })
    await user.click(within(inspector).getByRole('button', { name: /^Pixel regions/ }))
    await user.click(within(inspector).getByRole('button', { name: /^Other candidate causes/ }))
    expect(inspector).toHaveTextContent(
      'Moved x 0, y +12 px; 3% of the changed pixels stay after undoing it.',
    )
    expect(inspector).toHaveTextContent('Same picture, resampled or compressed differently.')
    expect(inspector).toHaveTextContent('Not tried')
    expect(inspector).toHaveTextContent('Resolved 8,640 → 0 changed pixels')
    await user.click(within(inspector).getAllByRole('button', { name: 'Edit above' })[0]!)
    expect(screen.getByLabelText('CSS to verify')).toHaveValue('h1 { zoom: 2 }')
  })

  it('shows only the selected box at first, previews from the list, and has three states', async () => {
    const user = userEvent.setup()
    const many = Array.from({ length: 41 }, (_, i) => ({
      ...FINDINGS[1]!,
      id: `f${i + 1}`,
      regions: ['r1', 'r2'],
    }))
    const data = report('c1', many)
    const rect = { x: 10, y: 100, w: 50, h: 50 }
    data.regions = ['r1', 'r2'].map((id) => ({
      id,
      reference: rect,
      target: rect,
      changedPixels: 9,
      meanDelta: 0.1,
    }))
    serve(done(data))
    open('/c/c1')
    const canvas = await screen.findByRole('region', { name: 'Reference canvas' })
    const boxes = () => canvas.querySelectorAll('.box').length
    expect(boxes()).toBe(0)
    const row = within(screen.getByRole('list', { name: 'Differences' })).getAllByRole('button')[4]!
    await user.hover(row)
    expect(boxes()).toBe(1)
    await user.unhover(row)
    expect(boxes()).toBe(0)
    await user.keyboard('n')
    expect(boxes()).toBe(1)
    expect(canvas.querySelectorAll('[data-region]')).toHaveLength(2)
    await more(user, 'Boxes', 'None')
    expect(canvas.querySelectorAll('.box, [data-region]')).toHaveLength(0)
    await more(user, 'Boxes', 'All')
    expect(boxes()).toBe(41)
    expect(canvas.querySelectorAll('.box-label')).toHaveLength(1)
  })

  it('lists the raw regions and what was suppressed apart from the findings', async () => {
    const user = userEvent.setup()
    const fix = {
      ...FINDINGS[0]!.fix!,
      scope: { matches: 12, affected: 3, safe: false, note: 'Used elsewhere.' },
    }
    const data = report('c1', [{ ...FINDINGS[0]!, regions: ['r1'], fix }])
    const rect = { x: 10, y: 100, w: 50, h: 50 }
    data.regions = ['r1', 'r2'].map((id) => ({
      id,
      reference: rect,
      target: rect,
      changedPixels: 9,
      meanDelta: 0.1,
    }))
    data.suppressed = [
      { regions: ['r2'], element: FINDINGS[1]!.target!, by: 'f1', reason: 'Moved by its parent' },
    ]
    serve(done(data))
    open('/c/c1?f=f1')
    const inspector = await screen.findByRole('complementary', { name: 'Inspector' })
    expect(inspector).toHaveTextContent(
      'Scope not safe. The selector matches 12 elements, 3 with this difference. Used elsewhere.',
    )
    await more(user, 'Raw pixel data')
    const suppressed = screen.getByRole('region', { name: 'Suppressed differences' })
    await user.click(within(suppressed).getByRole('button', { name: /Moved by its parent, explained by f1/ }))
    const canvas = screen.getByRole('region', { name: 'Reference canvas' })
    expect(canvas.querySelectorAll('.mark-dashed')).toHaveLength(1)
    await user.click(screen.getByRole('button', { name: /r2 9 px, in no finding/ }))
    expect(screen.getByRole('button', { name: /r2 9 px/ })).toHaveAttribute('aria-current', 'true')
    expect(await violations()).toEqual([])
  })

  it('shortens long selectors and paths until they are asked for', async () => {
    const user = userEvent.setup()
    const long = `a${':not(.x)'.repeat(40)}`
    const f = FINDINGS[1]!
    const finding = {
      ...f,
      cause: { ...f.cause, evidence: [`set by ${long}`] },
      target: { ...f.target!, breadcrumb: ['html.js.no-touch', 'body.home.page', 'main'] },
    }
    serve(done(report('c1', [finding])))
    open('/c/c1?f=f2')
    await user.click(await screen.findByRole('button', { name: /^Evidence/ }))
    await user.click(screen.getByRole('button', { name: 'Elements' }))
    const text = await screen.findByText(`set by ${long}`)
    expect(text).toHaveClass('line-clamp-2')
    await user.click(screen.getByRole('button', { name: 'Show all' }))
    expect(text).not.toHaveClass('line-clamp-2')
    expect(screen.getByText(/html\.js › body\.home › main/)).toBeVisible()
    await user.click(screen.getByRole('button', { name: 'Show full path' }))
    expect(screen.getByText(/html\.js\.no-touch › body\.home\.page › main/)).toBeVisible()
  })

  it('finds every action in the command palette', async () => {
    const user = userEvent.setup()
    serve(done())
    open('/c/c1')
    await list()
    await user.keyboard('{Control>}k{/Control}')
    await user.type(await screen.findByPlaceholderText('Search commands'), 'heatmap')
    expect(screen.getByRole('combobox')).toHaveAttribute(
      'aria-activedescendant',
      screen.getByRole('option', { selected: true }).id,
    )
    expect(await violations()).toEqual([])
    await user.keyboard('{Enter}')
    expect(location.search).toBe('?view=heatmap')
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument())
  })

  it('hides, resizes and remembers the panels', async () => {
    const user = userEvent.setup()
    serve(done())
    const { unmount } = open('/c/c1?f=f1')
    await list()
    const handle = screen.getByRole('separator', { name: 'Width of the list' })
    act(() => handle.focus())
    await user.keyboard('{ArrowRight}')
    expect(handle).toHaveAttribute('aria-valuenow', '324')
    await user.click(screen.getByRole('button', { name: 'Hide the list' }))
    expect(screen.queryByRole('list', { name: 'Differences' })).not.toBeInTheDocument()
    await user.keyboard('.')
    expect(screen.queryByRole('complementary')).not.toBeInTheDocument()
    await user.keyboard('.')
    expect(screen.getByRole('complementary', { name: 'Inspector' })).toBeInTheDocument()
    unmount()
    open('/c/c1?f=f1')
    await user.click(await screen.findByRole('button', { name: 'Show the list' }))
    expect(screen.getByRole('separator', { name: 'Width of the list' })).toHaveAttribute(
      'aria-valuenow',
      '324',
    )
  })

  it('moves through the list with the arrow keys', async () => {
    const user = userEvent.setup()
    serve(done())
    open('/c/c1')
    const all = await rows()
    act(() => all[0]!.focus())
    await user.keyboard('{ArrowDown}{ArrowDown}{ArrowUp}{Enter}')
    expect(all[1]).toHaveFocus()
    expect(location.search).toBe('?f=f2')
  })

  it('copies the selector', async () => {
    const user = userEvent.setup()
    serve(done())
    open('/c/c1?f=f1')
    await user.click(await screen.findByRole('button', { name: 'Copy the target selector' }))
    expect(await navigator.clipboard.readText()).toBe('.tgt-f1')
    expect(await screen.findByText('Copied.')).toBeInTheDocument()
  })

  it('says that nothing differs and still shows both pages', async () => {
    serve(done(report('c1', [])))
    open('/c/c1')
    expect(await screen.findByRole('heading', { name: 'No visual differences' })).toBeInTheDocument()
    expect(screen.getByRole('img', { name: 'Screenshot of the reference' })).toBeInTheDocument()
    expect(screen.getByRole('img', { name: 'Screenshot of the target' })).toBeInTheDocument()
    expect(screen.queryByRole('searchbox')).not.toBeInTheDocument()
    expect(await violations()).toEqual([])
  })

  it('opens unmatched elements in the inspector', async () => {
    const user = userEvent.setup()
    serve(done())
    open('/c/c1')
    await showList(user, /^Differences 3/, /^Unmatched/)
    expect(screen.getByText(/only in the areas around the differences/)).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /Offer/ }))
    expect(screen.getByRole('complementary', { name: 'Inspector' })).toHaveTextContent('Only in the target')
  })

  it('uses tabs on a small screen', async () => {
    const user = userEvent.setup()
    media.width = 375
    serve(done())
    open('/c/c1')
    expect(await screen.findByRole('slider')).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Report, 3' }))
    await user.click((await rows())[0]!)
    expect(screen.getByRole('button', { name: 'Inspector' })).toHaveAttribute('aria-pressed', 'true')
    expect(await violations()).toEqual([])
  })

  it('runs again with the options of the report', async () => {
    const user = userEvent.setup()
    const calls = serve({
      ...done(),
      'GET /api/comparisons/c1': record('c1', { group: 'g7' }),
      'POST /api/comparisons': {
        group: 'g2',
        comparisons: [record('c9', { group: 'g2', status: 'queued' })],
      },
      'GET /api/comparisons/c9': record('c9', { group: 'g2', status: 'queued' }),
    })
    open('/c/c1')
    await more(user, 'Run again')
    await waitFor(() => expect(location.pathname).toBe('/c/c9'))
    expect(calls.find((c) => c.method === 'POST')?.body).toMatchObject({
      reference: REFERENCE,
      viewports: [{ name: 'desktop' }],
      options: { threshold: 0.1 },
    })
  })
})

describe('shell', () => {
  it('opens the keyboard help and remembers the theme', async () => {
    const user = userEvent.setup()
    serve(home)
    open('/')
    await screen.findByText('None yet.')
    await user.keyboard('?')
    // The dialog is loaded on first use.
    expect(await screen.findByRole('dialog', { name: 'Keyboard shortcuts' })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: 'Close' }))
    await user.click(screen.getByRole('button', { name: 'Theme' }))
    await user.click(await screen.findByRole('menuitemradio', { name: 'Dark' }))
    expect(localStorage.getItem('piper-theme')).toBe('dark')
    expect(document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]')?.content).toBe('dark')
  })

  it('explains that the server cannot be reached', async () => {
    vi.stubGlobal('fetch', () => Promise.reject(new TypeError('failed')))
    open('/')
    expect(await screen.findByRole('alert')).toHaveTextContent('Cannot reach the Piper server.')
  })
})
