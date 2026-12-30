import { ArrowLeftRight, ChevronRight, X } from 'lucide-react'
import { lazy, Suspense, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { flushSync } from 'react-dom'
import { api } from '../api/client'
import type { Project } from '../api/types'
import { DeleteButton, IconButton } from '../components/marks'
import { Alert } from '../components/ui/alert'
import { Button } from '../components/ui/button'
import { Checkbox } from '../components/ui/checkbox'
import { CONTROL, Field, NativeSelect, TextArea, TextField } from '../components/ui/field'
import { announce } from '../lib/announce'
import { cn } from '../lib/cn'
import {
  buildRequest,
  countChanged,
  DESKTOP,
  formFrom,
  hasAdvancedError,
  MOBILE,
  parseViewport,
  type FormErrors,
  type FormState,
} from '../lib/form'
import { viewportSize } from '../lib/format'
import { navigate } from '../lib/router'
import { rememberRequest } from '../lib/session'

const SaveProject = lazy(() => import('./SaveProject'))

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
    // Rendered at once: a later focus would pull the typing away from the field the user went to.
    flushSync(() => {
      setErrors(found)
      if (hasAdvancedError(found)) setAdvanced(true)
    })
    element.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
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
      <div className="mb-6 flex min-h-8 flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <h1 id="new-comparison" className="text-xl font-semibold tracking-[-0.01em]">
          New comparison
        </h1>
        {projects.length > 0 && (
          <div className="flex items-center gap-2">
            {form.project && (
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
            )}
            <label htmlFor="project" className="text-muted">
              Project
            </label>
            <NativeSelect
              id="project"
              value={form.project}
              onChange={(e) => pickProject(e.target.value)}
              className="w-48"
            >
              <option value="">None</option>
              {projects.map((p) => (
                <option key={p.id} value={p.id}>
                  {p.name}
                </option>
              ))}
            </NativeSelect>
          </div>
        )}
      </div>

      <div className="grid gap-x-2 gap-y-4 md:grid-cols-[1fr_auto_1fr]">
        <TextField
          label="Reference URL"
          type="url"
          inputMode="url"
          autoComplete="url"
          spellCheck={false}
          large
          placeholder="https://"
          {...bind('reference')}
        />
        <IconButton
          icon={ArrowLeftRight}
          label="Swap the URLs"
          className="mt-8 max-md:hidden"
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
          large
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

      <div className="mt-6 flex flex-wrap items-center gap-2">
        <Button
          variant="ghost"
          size="lg"
          aria-expanded={advanced}
          aria-controls="advanced"
          onClick={() => setAdvanced(!advanced)}
          className="-ml-2 px-2 aria-expanded:bg-transparent"
        >
          <ChevronRight
            size={14}
            aria-hidden
            data-chevron
            className={cn('text-muted', advanced && 'rotate-90')}
          />
          Advanced options
          {changed > 0 && <span className="font-normal text-muted">{changed} changed</span>}
        </Button>
        <span className="flex-1" />
        <Button size="lg" onClick={openSave}>
          Save as project
        </Button>
        <Button type="submit" variant="default" size="lg" disabled={busy} className="min-w-32">
          {busy ? 'Starting…' : 'Compare'}
        </Button>
      </div>
      {failure && (
        <div className="mt-4">
          <Alert role="alert">{failure}</Alert>
        </div>
      )}

      <div id="advanced" hidden={!advanced} className="mt-3 space-y-8 rounded-lg bg-fill p-4 sm:p-5">
        <Group title="Capture">
          <Field label="Color scheme">
            {(control) => (
              <NativeSelect
                {...control}
                value={form.colorScheme}
                onChange={(e) => set('colorScheme', e.target.value === 'dark' ? 'dark' : 'light')}
              >
                <option value="light">Light</option>
                <option value="dark">Dark</option>
              </NativeSelect>
            )}
          </Field>
          <Field label="Wait until">
            {(control) => (
              <NativeSelect
                {...control}
                value={form.waitUntil}
                onChange={(e) => set('waitUntil', e.target.value === 'load' ? 'load' : 'networkidle')}
              >
                <option value="networkidle">Network is idle</option>
                <option value="load">Load event</option>
              </NativeSelect>
            )}
          </Field>
          <TextField label="Extra wait, ms" inputMode="numeric" {...bind('waitExtra')} />
          <TextField label="Timeout, s" inputMode="numeric" {...bind('timeout')} />
          <TextField
            label="Wait for selector"
            className="sm:col-span-2"
            mono
            spellCheck={false}
            {...bind('waitSelector')}
          />
          <TextField
            label="User agent"
            className="sm:col-span-2"
            mono
            spellCheck={false}
            {...bind('userAgent')}
          />
        </Group>
        <Group title="Comparison">
          <TextField
            label="Color threshold"
            inputMode="decimal"
            hint="0 is exact, 1 ignores everything"
            {...bind('threshold')}
          />
          <Checkbox
            label="Also verify fixes"
            checked={form.verify}
            onChange={(checked) => set('verify', checked)}
            className="self-start sm:col-span-3 sm:mt-7"
          />
          <TextArea
            label="Ignore selectors"
            className="sm:col-span-2"
            hint="One per line. Left out of the comparison."
            {...bind('ignoreSelectors')}
          />
          <TextArea
            label="Hide selectors"
            className="sm:col-span-2"
            hint="One per line. Hidden before the capture, e.g. a cookie banner."
            {...bind('hideSelectors')}
          />
        </Group>
        <Group
          title="Access"
          note="Headers and cookies go only to the origin of their page and are never saved."
        >
          <TextArea
            label="Reference headers"
            className="sm:col-span-2"
            hint="Name: value, one per line"
            {...bind('referenceHeaders')}
          />
          <TextArea
            label="Target headers"
            className="sm:col-span-2"
            hint="Name: value, one per line"
            {...bind('targetHeaders')}
          />
          <TextField
            label="Reference cookies"
            className="sm:col-span-2"
            hint="name=value; name=value"
            mono
            spellCheck={false}
            autoComplete="off"
            {...bind('referenceCookies')}
          />
          <TextField
            label="Target cookies"
            className="sm:col-span-2"
            hint="name=value; name=value"
            mono
            spellCheck={false}
            autoComplete="off"
            {...bind('targetCookies')}
          />
          <TextArea
            label="Allow internal hosts"
            className="sm:col-span-2"
            hint="host or host:port, one per line. Others on private networks are blocked."
            {...bind('allowInternal')}
          />
        </Group>
      </div>
      {saving && (
        <Suspense>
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
        </Suspense>
      )}
    </form>
  )
}

function Group({ title, note, children }: { title: string; note?: string; children: ReactNode }) {
  return (
    <fieldset>
      <legend className="text-lg font-semibold">{title}</legend>
      {note && <p className="mt-0.5 text-muted">{note}</p>}
      <div className="mt-3 grid gap-x-4 gap-y-4 sm:grid-cols-4">{children}</div>
    </fieldset>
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
  const toggles = [
    ['desktop', 'Desktop', DESKTOP],
    ['mobile', 'Mobile', MOBILE],
  ] as const
  return (
    <fieldset className="mt-5" aria-describedby="viewport-hint">
      <legend className="mb-1.5 font-medium">Viewports</legend>
      <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
        {toggles.map(([key, label, viewport]) => (
          <Checkbox
            key={key}
            label={label}
            detail={viewportSize(viewport)}
            checked={form[key]}
            onChange={(checked) => {
              set(key, checked)
              onChange()
            }}
          />
        ))}
        {form.custom.map((v) => (
          <span
            key={viewportSize(v)}
            className="inline-flex h-7 items-center gap-0.5 rounded-md bg-fill pr-0.5 pl-2.5"
          >
            {viewportSize(v)}
            <IconButton
              icon={X}
              size="icon-sm"
              label={`Remove ${viewportSize(v)}`}
              onClick={() =>
                set(
                  'custom',
                  form.custom.filter((x) => x !== v),
                )
              }
            />
          </span>
        ))}
        <span className="flex gap-1.5">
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
            className={cn(CONTROL, 'h-7 w-32')}
          />
          <Button onClick={add}>Add</Button>
        </span>
      </div>
      <p id="viewport-hint" className="mt-1.5 text-sm text-warn empty:hidden">
        {invalid ? 'Use WIDTHxHEIGHT or WIDTHxHEIGHT@RATIO, from 200 to 5000 px.' : error}
      </p>
    </fieldset>
  )
}
