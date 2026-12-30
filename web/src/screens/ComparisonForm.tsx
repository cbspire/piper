import { ArrowLeftRight, ChevronRight, X } from 'lucide-react'
import { useRef, useState, type FormEvent } from 'react'
import { api } from '../api/client'
import type { Project } from '../api/types'
import {
  Button,
  Checkbox,
  cx,
  DeleteButton,
  Dialog,
  IconButton,
  Notice,
  Select,
  TextArea,
  TextField,
} from '../components/ui'
import { announce } from '../lib/announce'
import {
  buildOptions,
  buildRequest,
  countChanged,
  DESKTOP,
  formFrom,
  hasAdvancedError,
  MOBILE,
  parseUrl,
  parseViewport,
  type FormErrors,
  type FormState,
} from '../lib/form'
import { viewportSize } from '../lib/format'
import { navigate } from '../lib/router'
import { rememberRequest } from '../lib/session'

interface Props {
  initial: FormState
  projects: Project[]
  onProjects: (projects: Project[]) => void
}

export function ComparisonForm({ initial, projects, onProjects }: Props) {
  const [form, setForm] = useState(initial)
  const [errors, setErrors] = useState<FormErrors>({})
  const [failure, setFailure] = useState<string>()
  const [busy, setBusy] = useState(false)
  const [advanced, setAdvanced] = useState(false)
  const [saving, setSaving] = useState(false)
  const element = useRef<HTMLFormElement>(null)

  const set = <K extends keyof FormState>(key: K, value: FormState[K]) => {
    setForm((f) => ({ ...f, [key]: value }))
    if (errors[key]) setErrors((e) => ({ ...e, [key]: undefined }))
  }
  /** Props of a text control bound to one key of the form. */
  const bind = <K extends keyof FormState>(key: K) => ({
    value: form[key] as string,
    error: errors[key],
    onChange: (e: { target: { value: string } }) => set(key, e.target.value as FormState[K]),
  })

  const reveal = (found: FormErrors) => {
    setErrors(found)
    if (hasAdvancedError(found)) setAdvanced(true)
    requestAnimationFrame(() => element.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus())
  }

  const submit = async (event: FormEvent) => {
    event.preventDefault()
    const { request, errors: found } = buildRequest(form)
    if (!request) return reveal(found)
    setErrors({})
    setBusy(true)
    setFailure(undefined)
    try {
      const { group, comparisons } = await api.create(request)
      rememberRequest(group, request)
      const first = comparisons[0]
      if (first) navigate(`/c/${encodeURIComponent(first.id)}`)
    } catch (e) {
      setFailure((e as Error).message)
      setBusy(false)
    }
  }

  const openSave = () => {
    const { errors: found } = buildRequest(form)
    if (Object.keys(found).length) return reveal(found)
    setSaving(true)
  }

  const pickProject = (id: string) => {
    const project = projects.find((p) => p.id === id)
    if (!project) return set('project', '')
    setForm(formFrom({ ...project, project: project.id }, project.options))
    setErrors({})
  }

  const changed = countChanged(form)

  return (
    <form ref={element} noValidate onSubmit={(e) => void submit(e)} aria-labelledby="new-comparison">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <h1 id="new-comparison" className="text-lg font-semibold">
          New comparison
        </h1>
        {projects.length > 0 && (
          <div className="flex items-center gap-2">
            <span className={cx(!form.project && 'invisible max-sm:hidden')}>
              <DeleteButton
                key={form.project}
                label="Delete this project"
                onDelete={async () => {
                  try {
                    await api.removeProject(form.project)
                    onProjects(projects.filter((p) => p.id !== form.project))
                    set('project', '')
                    announce('Project deleted.')
                  } catch (e) {
                    setFailure((e as Error).message)
                  }
                }}
              />
            </span>
            <label htmlFor="project">Project</label>
            <Select
              id="project"
              value={form.project}
              onChange={(e) => pickProject(e.target.value)}
              className="w-44!"
            >
              <option value="">None</option>
              {projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </Select>
          </div>
        )}
      </div>

      <div className="grid gap-x-2 gap-y-3 md:grid-cols-[1fr_auto_1fr]">
        <TextField
          label="Reference URL"
          type="url"
          inputMode="url"
          autoComplete="url"
          spellCheck={false}
          mono
          placeholder="https://"
          {...bind('reference')}
        />
        <IconButton
          icon={ArrowLeftRight}
          label="Swap the URLs"
          className="mt-6 h-8! max-md:hidden"
          onClick={() =>
            setForm((f) => ({
              ...f,
              reference: f.target,
              target: f.reference,
              referenceHeaders: f.targetHeaders,
              targetHeaders: f.referenceHeaders,
              referenceCookies: f.targetCookies,
              targetCookies: f.referenceCookies,
            }))
          }
        />
        <TextField
          label="Target URL"
          type="url"
          inputMode="url"
          autoComplete="url"
          spellCheck={false}
          mono
          placeholder="https://"
          {...bind('target')}
        />
      </div>

      <Viewports
        form={form}
        set={set}
        error={errors.viewports}
        onChange={() => setErrors((e) => ({ ...e, viewports: undefined }))}
      />

      <div className="mt-3 border">
        <button
          type="button"
          aria-expanded={advanced}
          aria-controls="advanced"
          onClick={() => setAdvanced(!advanced)}
          className="flex h-8 w-full items-center gap-1.5 px-2 hover:bg-hover focus-visible:-outline-offset-2"
        >
          <ChevronRight size={14} aria-hidden className={cx(advanced && 'rotate-90')} />
          Advanced options
          {changed > 0 && <span className="text-muted">{changed} changed</span>}
        </button>
        <div id="advanced" hidden={!advanced} className="border-t p-3">
          <div className="grid gap-x-4 gap-y-3 sm:grid-cols-2 lg:grid-cols-4">
            <div>
              <label htmlFor="scheme" className="mb-1 block font-medium">
                Color scheme
              </label>
              <Select
                id="scheme"
                className="h-8!"
                value={form.colorScheme}
                onChange={(e) => set('colorScheme', e.target.value === 'dark' ? 'dark' : 'light')}
              >
                <option value="light">Light</option>
                <option value="dark">Dark</option>
              </Select>
            </div>
            <TextField
              label="Color threshold"
              inputMode="decimal"
              mono
              hint="0 is exact, 1 ignores everything"
              {...bind('threshold')}
            />
            <div>
              <label htmlFor="wait-until" className="mb-1 block font-medium">
                Wait until
              </label>
              <Select
                id="wait-until"
                className="h-8!"
                value={form.waitUntil}
                onChange={(e) => set('waitUntil', e.target.value === 'load' ? 'load' : 'networkidle')}
              >
                <option value="networkidle">Network is idle</option>
                <option value="load">Load event</option>
              </Select>
            </div>
            <TextField label="Wait for selector" mono spellCheck={false} {...bind('waitSelector')} />
            <TextField label="Extra wait, ms" inputMode="numeric" mono {...bind('waitExtra')} />
            <TextField label="Timeout, s" inputMode="numeric" mono {...bind('timeout')} />
            <TextField
              label="User agent"
              className="lg:col-span-2"
              mono
              spellCheck={false}
              {...bind('userAgent')}
            />
            <TextArea
              label="Ignore selectors"
              className="lg:col-span-2"
              hint="One per line. Left out of the comparison."
              {...bind('ignoreSelectors')}
            />
            <TextArea
              label="Hide selectors"
              className="lg:col-span-2"
              hint="One per line. Hidden before the capture, e.g. a cookie banner."
              {...bind('hideSelectors')}
            />
          </div>
          <div className="mt-3 grid gap-x-4 gap-y-3 border-t pt-3 sm:grid-cols-2">
            <TextArea
              label="Reference headers"
              hint="Name: value, one per line"
              {...bind('referenceHeaders')}
            />
            <TextArea label="Target headers" hint="Name: value, one per line" {...bind('targetHeaders')} />
            <TextField
              label="Reference cookies"
              hint="name=value; name=value"
              mono
              spellCheck={false}
              autoComplete="off"
              {...bind('referenceCookies')}
            />
            <TextField
              label="Target cookies"
              hint="name=value; name=value"
              mono
              spellCheck={false}
              autoComplete="off"
              {...bind('targetCookies')}
            />
            <p className="text-sm text-muted sm:col-span-2">
              Headers and cookies go only to the origin of their page and are never saved.
            </p>
          </div>
          <div className="mt-3 grid gap-x-4 gap-y-3 border-t pt-3 sm:grid-cols-2">
            <TextArea
              label="Allow internal hosts"
              hint="host or host:port, one per line. Others on private networks are blocked."
              {...bind('allowInternal')}
            />
            <div className="space-y-2 sm:pt-5">
              <Checkbox
                label="Also verify fixes"
                checked={form.verify}
                onChange={(e) => set('verify', e.target.checked)}
              />
              <Checkbox
                label="Leave out content that changes between visits"
                checked={form.checkStability}
                onChange={(e) => set('checkStability', e.target.checked)}
              />
            </div>
          </div>
        </div>
      </div>

      {failure && (
        <div className="mt-3">
          <Notice role="alert">{failure}</Notice>
        </div>
      )}
      <div className="mt-3 flex items-center justify-end gap-2">
        <Button onClick={openSave} className="h-8!">
          Save as project
        </Button>
        <Button type="submit" kind="primary" disabled={busy} className="h-8! min-w-28">
          {busy ? 'Starting…' : 'Compare'}
        </Button>
      </div>
      {saving && (
        <SaveProject
          form={form}
          onClose={() => setSaving(false)}
          onSaved={(project) => {
            onProjects([project, ...projects.filter((p) => p.id !== project.id)])
            set('project', project.id)
            setSaving(false)
            announce('Project saved.')
          }}
        />
      )}
    </form>
  )
}

function Viewports({
  form,
  set,
  error,
  onChange,
}: {
  form: FormState
  set: <K extends keyof FormState>(key: K, value: FormState[K]) => void
  error?: string
  onChange: () => void
}) {
  const [text, setText] = useState('')
  const [invalid, setInvalid] = useState(false)
  const add = () => {
    const viewport = parseViewport(text)
    if (!viewport) return setInvalid(true)
    const exists = form.custom.some((v) => viewportSize(v) === viewportSize(viewport))
    if (!exists) set('custom', [...form.custom, viewport])
    setText('')
    onChange()
  }
  return (
    <fieldset className="mt-3" aria-describedby="viewport-hint">
      <legend className="mb-1 font-medium">Viewports</legend>
      <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
        <Checkbox
          label="Desktop"
          detail={viewportSize(DESKTOP)}
          checked={form.desktop}
          onChange={(e) => {
            set('desktop', e.target.checked)
            onChange()
          }}
        />
        <Checkbox
          label="Mobile"
          detail={viewportSize(MOBILE)}
          checked={form.mobile}
          onChange={(e) => {
            set('mobile', e.target.checked)
            onChange()
          }}
        />
        {form.custom.map((v) => (
          <span
            key={viewportSize(v)}
            className="inline-flex h-7 items-center border border-control pl-2 font-mono text-sm"
          >
            {viewportSize(v)}
            <IconButton
              icon={X}
              label={`Remove ${viewportSize(v)}`}
              className="h-6! w-6!"
              onClick={() =>
                set(
                  'custom',
                  form.custom.filter((x) => x !== v),
                )
              }
            />
          </span>
        ))}
        <span className="flex">
          <input
            aria-label="Custom viewport, width x height @ pixel ratio"
            aria-invalid={invalid || undefined}
            placeholder="1280x800@2"
            value={text}
            onChange={(e) => {
              setText(e.target.value)
              setInvalid(false)
            }}
            onKeyDown={(e) => {
              if (e.key !== 'Enter') return
              e.preventDefault()
              add()
            }}
            className="h-7 w-32 border border-r-0 border-control bg-bg px-2 font-mono text-sm aria-invalid:border-accent"
          />
          <Button onClick={add}>Add</Button>
        </span>
      </div>
      <p id="viewport-hint" className="text-sm text-accent">
        {invalid ? 'Use WIDTHxHEIGHT or WIDTHxHEIGHT@RATIO, from 200 to 5000 px.' : error}
      </p>
    </fieldset>
  )
}

function SaveProject({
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
        data-autofocus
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
      <div className="mt-4 flex justify-end gap-2">
        <Button onClick={onClose}>Cancel</Button>
        <Button kind="primary" disabled={busy} onClick={() => void save()}>
          Save
        </Button>
      </div>
    </Dialog>
  )
}
