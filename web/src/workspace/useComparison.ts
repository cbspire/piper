import { useCallback, useEffect, useState } from 'react'
import { api } from '../api/client'
import type { ComparisonRecord, Report } from '../api/types'

export const isActive = (r: ComparisonRecord) => r.status === 'queued' || r.status === 'running'

/** Fixes are tried on a finished comparison; its report can still be read. */
export const isVerifying = (r: ComparisonRecord) => r.status === 'done' && r.stage === 'verifying'

const POLL = 1000

interface State {
  record?: ComparisonRecord
  /** The comparisons started together, one per viewport. */
  group: ComparisonRecord[]
  report?: Report
  error?: string
}

/** Follows a comparison until it ends, then loads its report. */
export function useComparison(id: string) {
  const [state, setState] = useState<State>({ group: [] })
  const [attempt, setAttempt] = useState(0)

  useEffect(() => {
    const abort = new AbortController()
    let timer = 0
    let loaded = false
    let verifying = false
    const poll = async () => {
      try {
        const record = await api.get(id, abort.signal)
        // The group is a detail of the toolbar: without it the comparison still works.
        const recent = record.group ? await api.list(100, abort.signal).catch(() => []) : []
        const siblings = recent.filter((r) => r.group === record.group && r.id !== id)
        const group = [...siblings, record].sort(
          (a, b) => b.viewport.width - a.viewport.width || a.id.localeCompare(b.id),
        )
        if (abort.signal.aborted) return
        setState((s) => ({ ...s, record, group, error: undefined }))
        const verified = verifying && !isVerifying(record)
        verifying = isVerifying(record)
        if (record.status === 'done' && (!loaded || verified)) {
          const report = await api.report(id, abort.signal)
          if (abort.signal.aborted) return
          loaded = true
          setState((s) => ({ ...s, report }))
        }
        if (verifying || group.some(isActive)) timer = window.setTimeout(() => void poll(), POLL)
      } catch (e) {
        if (abort.signal.aborted) return
        // With a report on screen a lost answer must not end the wait for the verification.
        if (loaded) timer = window.setTimeout(() => void poll(), POLL)
        else setState((s) => ({ ...s, error: (e as Error).message }))
      }
    }
    void poll()
    return () => {
      abort.abort()
      window.clearTimeout(timer)
    }
  }, [id, attempt])

  /** Also starts following again, e.g. after a verification was requested. */
  const retry = useCallback(() => setAttempt((n) => n + 1), [])
  const setRecord = useCallback((record: ComparisonRecord) => {
    setState((s) => ({ ...s, record, group: s.group.map((r) => (r.id === record.id ? record : r)) }))
  }, [])
  const setReport = useCallback((update: (report: Report) => Report) => {
    setState((s) => (s.report ? { ...s, report: update(s.report) } : s))
  }, [])
  return { ...state, retry, setRecord, setReport }
}
