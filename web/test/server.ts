import { vi } from 'vitest'

export interface Call {
  method: string
  path: string
  body: unknown
}

/** Replaces fetch. Routes are "METHOD /path"; a function answer gets the call; a Response is sent as it is. */
export function serve(routes: Record<string, unknown>) {
  const calls: Call[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn((input: string, init: RequestInit = {}) => {
      const path = input.split('?')[0] ?? input
      const body: unknown = typeof init.body === 'string' ? JSON.parse(init.body) : undefined
      const call = { method: init.method ?? 'GET', path, body }
      calls.push(call)
      const route = routes[`${call.method} ${path}`]
      const answer: unknown = typeof route === 'function' ? (route as (c: Call) => unknown)(call) : route
      if (answer instanceof Response) return Promise.resolve(answer)
      if (answer === undefined)
        return Promise.resolve(Response.json({ error: `no route ${path}` }, { status: 404 }))
      return Promise.resolve(Response.json(answer))
    }),
  )
  return calls
}

export const HEALTH = { version: '1.0', chromium: '/usr/bin/chromium', authRequired: false }
