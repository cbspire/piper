import { useState, type FormEvent } from 'react'
import { api, ApiError } from '../api/client'
import { Button, TextField } from '../components/ui'

export function Token({ onDone }: { onDone: () => void }) {
  const [token, setToken] = useState('')
  const [error, setError] = useState<string>()
  const [busy, setBusy] = useState(false)
  const submit = async (event: FormEvent) => {
    event.preventDefault()
    if (!token.trim()) return setError('Enter the token.')
    setBusy(true)
    try {
      await api.session(token.trim())
      onDone()
    } catch (e) {
      setError(
        e instanceof ApiError && e.status !== 401 && e.status !== 403
          ? e.message
          : 'This token is not valid.',
      )
      setBusy(false)
    }
  }
  return (
    <main className="mx-auto w-full max-w-sm px-4 pt-[18vh]">
      <h1 className="mb-4 text-lg font-semibold">Access token required</h1>
      <form noValidate onSubmit={(e) => void submit(e)}>
        <TextField
          label="Token"
          type="password"
          autoComplete="current-password"
          autoFocus
          mono
          value={token}
          onChange={(e) => {
            setToken(e.target.value)
            setError(undefined)
          }}
          error={error}
          hint="The token this server was started with."
        />
        <Button type="submit" kind="primary" disabled={busy} className="mt-3 h-8!">
          Continue
        </Button>
      </form>
    </main>
  )
}
