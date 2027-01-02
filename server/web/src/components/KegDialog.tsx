import { useEffect, useRef, useState, type FormEvent } from 'react'
import { useHub } from '../context'
import type { Brew, Keg, Recipe, TapList } from '../types'
import { api, APIError, errorMessage } from '../lib/api'
import { canFillKeg, kegStates, newKegID } from '../lib/taps'
import { dateLabel } from '../lib/utils'
import { useAuthoringDraft } from './AuthoringDraft'
import { Button, ErrorBanner, Field, Modal } from './ui'

function optionalNumber(value: string) {
  return value === '' ? null : Number(value)
}

const kegForm = (keg?: Keg) => ({
  brew_id: keg?.brew_id || '',
  name: keg?.name || '',
  brewery: keg?.brewery || '',
  style: keg?.style || '',
  abv: keg?.abv?.toString() || '',
  ibu: keg?.ibu?.toString() || '',
  liters: keg?.liters?.toString() || '',
  filled_on: keg?.filled_on || '',
  state: keg?.state || 'conditioning',
  description: keg?.description || '',
  label: keg?.label || '',
  notes: keg?.notes || '',
})
type KegForm = ReturnType<typeof kegForm>

const fieldNames: Record<keyof KegForm, string> = {
  brew_id: 'Brew',
  name: 'Beer',
  brewery: 'Brewery',
  style: 'Style',
  abv: 'ABV',
  ibu: 'IBU',
  liters: 'Keg size',
  filled_on: 'Filled',
  state: 'Status',
  description: 'Description',
  label: 'Keg name or number',
  notes: 'Private notes',
}

const kegFields = Object.keys(fieldNames) as (keyof KegForm)[]
type KegDraft = {
  id: string
  opened: KegForm
  form: KegForm
  followBrewStyle?: boolean
  attemptedCreate?: boolean
}

function isKegForm(value: unknown): value is KegForm {
  if (!value || typeof value !== 'object') return false
  const fields = value as Record<string, unknown>
  return (
    Object.keys(fields).length === kegFields.length &&
    kegFields.every((name) => typeof fields[name] === 'string') &&
    Object.hasOwn(kegStates, String(fields.state))
  )
}

// Keep the owner's own edits and take everything else from the newer keg.
function mergeKeg(opened: KegForm, typed: KegForm, latest: KegForm) {
  const edited = kegFields.filter(
    (field) =>
      typed[field] !== opened[field] &&
      !(field === 'state' && (latest.state === 'tapped' || typed.state === 'tapped'))
  )
  return {
    form: { ...latest, ...Object.fromEntries(edited.map((field) => [field, typed[field]])) },
    both: edited.filter(
      (field) => latest[field] !== opened[field] && latest[field] !== typed[field]
    ),
  }
}

// A brew without a recorded revision has no reliable style suggestion.
function useBrewStyle(brew: Brew | undefined, recipes: Recipe[]) {
  const id = brew?.recipe_id
  const revision = brew?.recipe_revision
  const current = recipes.find((recipe) => recipe.id === id && recipe.revision === revision)
  const archiveID = id && revision && revision > 0 && !current ? id : ''
  const [archive, setArchive] = useState<{ id: string; recipes: Recipe[] }>()
  useEffect(() => {
    if (!archiveID) return
    const controller = new AbortController()
    api<Recipe[]>(`/recipes/${encodeURIComponent(archiveID)}/revisions`, {
      signal: controller.signal,
    })
      .then((recipes) => {
        if (!controller.signal.aborted) setArchive({ id: archiveID, recipes })
      })
      .catch(() => {
        if (!controller.signal.aborted) setArchive({ id: archiveID, recipes: [] })
      })
    return () => controller.abort()
  }, [archiveID])
  if (!id || !revision || revision < 1) return ''
  if (current) return current.style || ''
  if (archive?.id !== id) return undefined
  return (
    archive.recipes.find((recipe) => recipe.id === id && recipe.revision === revision)?.style || ''
  )
}

export function KegDialog({
  keg,
  brew: initialBrew,
  onClose,
  onSaved,
}: {
  keg?: Keg
  brew?: Brew
  onClose: () => void
  onSaved: () => void
}) {
  const hub = useHub()
  // The journal polls while this dialog is open. Keep its reviewed recipe link.
  const [brew] = useState(initialBrew)
  const [followBrewStyle, setFollowBrewStyle] = useState(!keg)
  const [newID, setNewID] = useState(newKegID)
  const [attemptedCreate, setAttemptedCreate] = useState(false)
  const [revision, setRevision] = useState(keg?.revision || 0)
  const [opened, setOpened] = useState(() => {
    const baseline = kegForm(keg)
    return brew ? { ...baseline, brew_id: brew.id, name: brew.recipe_name || '' } : baseline
  })
  const [form, setForm] = useState(opened)
  const source = keg ? undefined : brew || hub.brews.find((item) => item.id === form.brew_id)
  const suggestedStyle = useBrewStyle(source, hub.recipes)
  // A submitted draft retains its exact values and ID across an uncertain reply.
  const automaticStyle = followBrewStyle && !attemptedCreate
  const values = automaticStyle ? { ...form, style: suggestedStyle || '' } : form
  const baseline = brew ? { ...opened, style: suggestedStyle || '' } : opened
  const loadingStyle = automaticStyle && suggestedStyle === undefined
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const alert = useRef<HTMLDivElement>(null)
  const dirty =
    attemptedCreate ||
    (!keg && !followBrewStyle && suggestedStyle === undefined) ||
    kegFields.some((field) => baseline[field] !== values[field])
  const draft = useAuthoringDraft<KegDraft>({
    scope: 'keg',
    record: keg?.id || (brew ? `new:brew:${brew.id}` : 'new:manual'),
    revision: keg
      ? revision
      : JSON.stringify([
          opened.brew_id,
          opened.name,
          brew?.recipe_id && brew.recipe_revision ? [brew.recipe_id, brew.recipe_revision] : '',
        ]),
    value: {
      id: keg?.id || newID,
      opened: baseline,
      form: values,
      followBrewStyle,
      attemptedCreate,
    },
    dirty,
    validate(value) {
      if (!value || typeof value !== 'object') return false
      const entry = value as Partial<KegDraft>
      return (
        typeof entry.id === 'string' &&
        (keg ? entry.id === keg.id : /^[0-9a-f]{32}$/.test(entry.id)) &&
        isKegForm(entry.opened) &&
        isKegForm(entry.form) &&
        (!(keg || brew) || entry.form.brew_id === opened.brew_id)
      )
    },
    restore(saved) {
      if (!keg) {
        setNewID(saved.id)
        setFollowBrewStyle(saved.followBrewStyle === true)
        // Recover the exact request even if the journal's suggested name changed.
        setForm(saved.form)
        setAttemptedCreate(
          saved.attemptedCreate ??
            kegFields.every((field) => saved.form[field] === saved.opened[field])
        )
        return
      }
      applyEdits(saved.opened, saved.form, opened)
    },
    discard() {
      setForm(opened)
      setFollowBrewStyle(!keg)
      setAttemptedCreate(false)
      setError('')
      if (!keg) setNewID(newKegID())
    },
  })
  // A prefilled journal draft may be retrying a creation whose reply was lost.
  // Resolve that copy before sending its preset fields under a new request ID.
  const needsRecovery = !keg && !dirty && draft.needsRecovery
  function close() {
    if (pending) return
    draft.flush()
    onClose()
  }
  // The form is taller than a phone, so an error at the top can be off screen.
  useEffect(() => {
    if (error) alert.current?.scrollIntoView?.({ block: 'start' })
  }, [error])
  function update(change: Partial<KegForm>) {
    setForm((current) => ({ ...current, ...change }))
  }
  function chooseBrew(id: string) {
    const previous = hub.brews.find((item) => item.id === form.brew_id)
    const chosen = hub.brews.find((item) => item.id === id)
    // Details filled in from the last brew follow the new one. Typed ones stay.
    setAttemptedCreate(false)
    update({
      brew_id: id,
      name: form.name === (previous?.recipe_name || '') ? chosen?.recipe_name || '' : form.name,
    })
  }
  function applyEdits(previous: KegForm, typed: KegForm, newer: KegForm) {
    const merged = mergeKeg(previous, typed, newer)
    setForm(merged.form)
    if (kegFields.every((field) => previous[field] === newer[field])) return
    const replaced = merged.both.map((field) => {
      const value = field === 'state' ? kegStates[newer.state] : newer[field] || 'blank'
      return `${fieldNames[field]} (now ${value.length > 60 ? value.slice(0, 60) + '…' : value})`
    })
    setError(
      [
        'This keg changed while you were editing. The form has those changes and yours. Check it, then save again.',
        newer.state === 'tapped' &&
          previous.state !== 'tapped' &&
          'It is now on tap, so its status stays that way.',
        replaced.length && `Saving replaces ${replaced.join(', ')}.`,
      ]
        .filter(Boolean)
        .join(' ')
    )
  }
  // Someone else saved this keg first. Show both sets of changes before saving.
  async function catchUp(id: string) {
    try {
      const latest = (await api<TapList>('/taps')).kegs.find((item) => item.id === id)
      if (!latest || latest.revision === revision) return
      const newer = kegForm(latest)
      // The local copy is now based on the revision we just read.
      draft.clear()
      setRevision(latest.revision)
      setOpened(newer)
      applyEdits(opened, form, newer)
    } catch {
      // The first error is still on screen.
    }
  }
  async function save(event: FormEvent) {
    event.preventDefault()
    if (pending || needsRecovery || loadingStyle) return
    // Preserve the request ID even when a journal's prefilled keg needs no edits.
    if (!keg) {
      setAttemptedCreate(true)
      setForm(values)
    }
    setPending(true)
    setError('')
    try {
      await api(keg ? `/kegs/${keg.id}` : '/kegs', {
        method: keg ? 'PUT' : 'POST',
        body: {
          ...values,
          ...(!keg && { id: newID }),
          abv: optionalNumber(form.abv),
          ibu: optionalNumber(form.ibu),
          liters: optionalNumber(form.liters),
          revision,
        },
      })
    } catch (error) {
      setError(errorMessage(error))
      if (error instanceof APIError && [404, 409].includes(error.status)) {
        // From a brew page, onSaved leaves the page and would lose this form.
        if (!brew) onSaved()
        if (keg && error.status === 409) await catchUp(keg.id)
      }
      setPending(false)
      return
    }
    draft.clear()
    hub.notify(keg ? 'Keg saved.' : 'Keg added.')
    onClose()
    onSaved()
  }
  return (
    <Modal
      title={keg ? 'Edit keg' : brew ? 'Fill a serving keg' : 'Add a keg'}
      onClose={close}
      actions={
        <>
          <Button variant="secondary" onClick={close} disabled={pending}>
            {dirty ? 'Close' : 'Cancel'}
          </Button>
          <Button type="submit" form="keg-form" disabled={pending || needsRecovery || loadingStyle}>
            {pending ? 'Saving…' : 'Save keg'}
          </Button>
        </>
      }
    >
      <div ref={alert}>
        <ErrorBanner message={error} />
      </div>
      {draft.notice}
      <form id="keg-form" inert={pending} onSubmit={(event) => void save(event)}>
        {!keg && !brew && (
          <Field label="Brew">
            <select value={form.brew_id} onChange={(event) => chooseBrew(event.target.value)}>
              <option value="">Not brewed on this Hub</option>
              {hub.brews.filter(canFillKeg).map((item) => (
                <option key={item.id} value={item.id}>
                  {item.recipe_name || 'Manual brew'} ·{' '}
                  {dateLabel(item.started_at || item.observed_at)}
                </option>
              ))}
            </select>
          </Field>
        )}
        <Field label="Beer">
          <input
            required
            maxLength={80}
            value={form.name}
            onChange={(event) => update({ name: event.target.value })}
          />
        </Field>
        <div className="form-grid">
          <Field label="Brewery">
            <input
              maxLength={80}
              value={form.brewery}
              onChange={(event) => update({ brewery: event.target.value })}
            />
          </Field>
          <Field label="Style">
            <input
              maxLength={80}
              value={values.style}
              placeholder={loadingStyle ? 'Loading recipe style…' : undefined}
              onChange={(event) => {
                setFollowBrewStyle(false)
                update({ style: event.target.value })
              }}
            />
          </Field>
          <Field label="ABV (%)">
            <input
              type="number"
              min="0"
              max="30"
              step="any"
              value={form.abv}
              onChange={(event) => update({ abv: event.target.value })}
            />
          </Field>
          <Field label="IBU">
            <input
              type="number"
              min="0"
              max="200"
              step="any"
              value={form.ibu}
              onChange={(event) => update({ ibu: event.target.value })}
            />
          </Field>
        </div>
        <Field label="Description for guests">
          <textarea
            rows={3}
            maxLength={280}
            value={form.description}
            onChange={(event) => update({ description: event.target.value })}
          />
        </Field>
        <div className="form-grid">
          {form.state !== 'tapped' && (
            <Field label="Status">
              <select
                value={form.state}
                onChange={(event) => update({ state: event.target.value as Keg['state'] })}
              >
                {(['conditioning', 'ready', 'finished'] as const).map((state) => (
                  <option key={state} value={state}>
                    {kegStates[state]}
                  </option>
                ))}
              </select>
            </Field>
          )}
          <Field label="Keg name or number">
            <input
              maxLength={20}
              value={form.label}
              onChange={(event) => update({ label: event.target.value })}
            />
          </Field>
          <Field label="Filled">
            <input
              type="date"
              value={form.filled_on}
              onChange={(event) => update({ filled_on: event.target.value })}
            />
          </Field>
          <Field label="Keg size (L)">
            <input
              type="number"
              min="0.1"
              max="120"
              step="any"
              value={form.liters}
              onChange={(event) => update({ liters: event.target.value })}
            />
          </Field>
        </div>
        <Field label="Private notes">
          <textarea
            rows={3}
            maxLength={2000}
            value={form.notes}
            onChange={(event) => update({ notes: event.target.value })}
          />
        </Field>
      </form>
    </Modal>
  )
}
