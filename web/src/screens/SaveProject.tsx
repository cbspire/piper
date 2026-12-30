import { useState } from 'react'
import { api } from '../api/client'
import type { Project } from '../api/types'
import { Button } from '../components/ui/button'
import { Dialog } from '../components/ui/dialog'
import { TextField } from '../components/ui/field'
import { buildOptions, parseUrl, type FormState } from '../lib/form'

export default function SaveProject({
  form,
  onClose,
  onSaved,
}: {
  form: FormState
  onClose: () => void
  onSaved: (project: Project) => void
}) {
  const [name, setName] = useState('')
  const [error, setError] = useState<string>()
  const [busy, setBusy] = useState(false)
  const save = async () => {
    if (!name.trim()) return setError('Enter a name.')
    setBusy(true)
    try {
      onSaved(
        await api.saveProject({
          name: name.trim(),
          reference: parseUrl(form.reference) ?? form.reference,
          target: parseUrl(form.target) ?? form.target,
          options: buildOptions(form),
        }),
      )
    } catch (e) {
      setError((e as Error).message)
      setBusy(false)
    }
  }
  return (
    <Dialog title="Save as project" onClose={onClose}>
      <TextField
        label="Name"
        autoFocus
        value={name}
        error={error}
        hint="Saves the URLs, the first viewport and the options. Not the headers and cookies."
        onChange={(e) => {
          setName(e.target.value)
          setError(undefined)
        }}
        onKeyDown={(e) => {
          if (e.key !== 'Enter') return
          e.preventDefault()
          void save()
        }}
      />
      <div className="mt-5 flex justify-end gap-2">
        <Button onClick={onClose}>Cancel</Button>
        <Button variant="default" disabled={busy} onClick={() => void save()}>
          Save
        </Button>
      </div>
    </Dialog>
  )
}
