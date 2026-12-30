import { lazy, Suspense, useEffect, useState } from 'react'
import { api, ApiError, onUnauthorized } from './api/client'
import type { Health } from './api/types'
import { Header } from './components/Header'
import { Alert } from './components/ui/alert'
import { Button } from './components/ui/button'
import { TooltipProvider } from './components/ui/tooltip'
import { useAnnouncement } from './lib/announce'
import { useKeys } from './lib/hooks'
import { navigate, parseRoute, usePath } from './lib/router'
import { Home } from './screens/Home'
import { Token } from './screens/Token'
import { Workspace } from './workspace/Workspace'

const Help = lazy(() => import('./components/Help'))

export function App() {
  const route = parseRoute(usePath())
  const message = useAnnouncement()
  const [health, setHealth] = useState<Health>()
  const [error, setError] = useState<string>()
  const [locked, setLocked] = useState(false)
  const [help, setHelp] = useState(false)
  const [attempt, setAttempt] = useState(0)

  useEffect(() => onUnauthorized(() => setLocked(true)), [])
  useEffect(() => {
    const abort = new AbortController()
    api.health(abort.signal).then(
      (h) => {
        setHealth(h)
        setError(undefined)
      },
      (e: unknown) => {
        if (!abort.signal.aborted && !(e instanceof ApiError && e.status === 401))
          setError((e as Error).message)
      },
    )
    return () => abort.abort()
  }, [attempt])

  useKeys((key) => {
    if (key !== '?') return false
    setHelp(true)
    return true
  })

  const openHelp = () => setHelp(true)
  const comparison = route.name === 'comparison'

  return (
    <TooltipProvider delayDuration={400} skipDelayDuration={200}>
      <div aria-live="polite" className="sr-only">
        {message}
      </div>
      {locked ? (
        <>
          <Header onHelp={openHelp} />
          <Token
            onDone={() => {
              setLocked(false)
              setAttempt((n) => n + 1)
            }}
          />
        </>
      ) : comparison ? (
        <Workspace key={route.id} id={route.id} onHelp={openHelp} />
      ) : (
        <>
          <Header onHelp={openHelp} />
          {error ? (
            <main className="mx-auto w-full max-w-xl px-4 pt-[14vh]">
              <h1 className="mb-3 text-xl font-semibold">Piper cannot be reached</h1>
              <Alert role="alert" action={<Button onClick={() => setAttempt((n) => n + 1)}>Retry</Button>}>
                {error}
              </Alert>
            </main>
          ) : route.name === 'home' ? (
            <Home health={health} />
          ) : (
            <main className="mx-auto w-full max-w-xl px-4 pt-[14vh]">
              <h1 className="mb-1 text-xl font-semibold">Page not found</h1>
              <p className="mb-5 text-muted">Nothing is stored at this address.</p>
              <Button onClick={() => navigate('/')}>New comparison</Button>
            </main>
          )}
        </>
      )}
      {help && (
        <Suspense>
          <Help onClose={() => setHelp(false)} />
        </Suspense>
      )}
    </TooltipProvider>
  )
}
