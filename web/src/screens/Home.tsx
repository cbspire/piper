import { useCallback, useEffect, useRef, useState } from 'react'
import { api } from '../api/client'
import type { ComparisonRecord, Health, Project } from '../api/types'
import { Notice } from '../components/ui'
import { formFrom } from '../lib/form'
import { clearDraft, peekDraft } from '../lib/session'
import { ComparisonForm } from './ComparisonForm'
import { Recent } from './Recent'

const isActive = (r: ComparisonRecord) => r.status === 'queued' || r.status === 'running'

export function Home({ health }: { health?: Health }) {
  const [records, setRecords] = useState<ComparisonRecord[]>()
  const [projects, setProjects] = useState<Project[]>([])
  const [error, setError] = useState<string>()
  const [initial] = useState(() => peekDraft() ?? formFrom({ reference: '', target: '' }))
  const active = records?.some(isActive) ?? false
  const alive = useRef(true)

  const load = useCallback(async () => {
    try {
      const list = await api.list(50)
      if (!alive.current) return
      setRecords(list)
      setError(undefined)
    } catch (e) {
      if (alive.current) setError((e as Error).message)
    }
  }, [])

  useEffect(() => {
    alive.current = true
    document.title = 'Piper'
    clearDraft()
    // eslint-disable-next-line react-hooks/set-state-in-effect -- state is set after the request
    void load()
    api.projects().then(
      (list) => alive.current && setProjects(list),
      () => undefined, // The recent list reports connection problems.
    )
    return () => {
      alive.current = false
    }
  }, [load])

  useEffect(() => {
    if (!active) return
    const timer = window.setInterval(() => void load(), 2000)
    return () => window.clearInterval(timer)
  }, [active, load])

  return (
    <main className="mx-auto w-full max-w-5xl px-4 pt-5 pb-10">
      {health && !health.chromium && (
        <div className="mb-4">
          <Notice role="status">
            Chromium was not found on the server. Comparisons cannot run until it is installed.
          </Notice>
        </div>
      )}
      <ComparisonForm initial={initial} projects={projects} onProjects={setProjects} />
      <Recent
        records={records}
        error={error}
        onReload={() => void load()}
        onError={setError}
        onRemoved={(id) => setRecords((r) => r?.filter((x) => x.id !== id))}
      />
      {health && <p className="mt-6 text-sm text-muted">Piper {health.version}</p>}
    </main>
  )
}
