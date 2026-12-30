import type {
  ArtifactName,
  ComparisonRecord,
  Credentials,
  CreateRequest,
  Finding,
  Health,
  Options,
  Project,
  Report,
  Verification,
} from './types'

export class ApiError extends Error {
  readonly status: number

  constructor(status: number, message: string) {
    super(message)
    this.status = status
  }
}

const unauthorizedListeners = new Set<() => void>()

/** Called whenever the API answers 401. */
export function onUnauthorized(listener: () => void): () => void {
  unauthorizedListeners.add(listener)
  return () => unauthorizedListeners.delete(listener)
}

async function request<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  let response: Response
  try {
    response = await fetch(path, {
      method,
      signal,
      credentials: 'same-origin',
      headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    })
  } catch (error) {
    if (signal?.aborted) throw error
    throw new ApiError(0, 'Cannot reach the Piper server.')
  }
  if (response.status === 204) return undefined as T
  const data: unknown = await response.json().catch(() => null)
  if (!response.ok) {
    if (response.status === 401 && path !== '/api/session') unauthorizedListeners.forEach((l) => l())
    const message = (data as { error?: unknown } | null)?.error
    throw new ApiError(
      response.status,
      typeof message === 'string' && message ? message : `The server answered ${response.status}.`,
    )
  }
  if (data === null) throw new ApiError(response.status, 'The server sent an answer that is not JSON.')
  return data as T
}

const comparison = (id: string) => `/api/comparisons/${encodeURIComponent(id)}`

export const api = {
  health: (signal?: AbortSignal) => request<Health>('GET', '/api/health', undefined, signal),
  session: (token: string) => request<unknown>('POST', '/api/session', { token }),
  create: (body: CreateRequest) =>
    request<{ group: string; comparisons: ComparisonRecord[] }>('POST', '/api/comparisons', body),
  list: async (limit: number, signal?: AbortSignal) =>
    (
      await request<{ comparisons: ComparisonRecord[] | null }>(
        'GET',
        `/api/comparisons?limit=${limit}`,
        undefined,
        signal,
      )
    ).comparisons ?? [],
  get: (id: string, signal?: AbortSignal) =>
    request<ComparisonRecord>('GET', comparison(id), undefined, signal),
  report: async (id: string, signal?: AbortSignal) =>
    normalizeReport(await request<Report>('GET', `${comparison(id)}/report`, undefined, signal)),
  cancel: (id: string) => request<ComparisonRecord>('POST', `${comparison(id)}/cancel`),
  remove: (id: string) => request<void>('DELETE', comparison(id)),
  /** Tries the fixes of the whole report in the background. The credentials are those of the target. */
  verifyAll: (id: string, credentials?: Credentials) =>
    request<ComparisonRecord>('POST', `${comparison(id)}/verify`, { credentials }),
  verify: (id: string, finding: string, css?: string, credentials?: Credentials) =>
    request<Verification>('POST', `${comparison(id)}/findings/${encodeURIComponent(finding)}/verify`, {
      css,
      credentials,
    }),
  projects: async (signal?: AbortSignal) =>
    (await request<{ projects: Project[] | null }>('GET', '/api/projects', undefined, signal)).projects ?? [],
  saveProject: (body: { name: string; reference: string; target: string; options: Partial<Options> }) =>
    request<Project>('POST', '/api/projects', body),
  removeProject: (id: string) => request<void>('DELETE', `/api/projects/${encodeURIComponent(id)}`),
}

export const artifactUrl = (id: string, name: ArtifactName) => `${comparison(id)}/artifacts/${name}`
export const exportUrl = (id: string, format: 'json' | 'html' | 'markdown') =>
  `${comparison(id)}/export?format=${format}`

/** Replaces the nulls Go writes for empty slices. */
export function normalizeReport(report: Report): Report {
  return {
    ...report,
    findings: (report.findings ?? []).map((f): Finding => ({
      ...f,
      regions: f.regions ?? [],
      styles: f.styles ?? [],
    })),
    regions: report.regions ?? [],
    bands: report.bands ?? [],
    unmatched: report.unmatched ?? [],
    implementation: report.implementation ?? [],
    ignored: report.ignored ?? [],
    warnings: report.warnings ?? [],
  }
}
