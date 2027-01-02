import { useState, type FormEvent } from 'react'
import { Beer, ExternalLink, Palette, Pencil, Plus, Settings2, Trash2 } from 'lucide-react'
import { useHub, useResource } from '../context'
import type { Keg, TapList } from '../types'
import { api, APIError, errorMessage } from '../lib/api'
import { deleteAuthoringDrafts } from '../lib/authoringDrafts'
import { beerMeasurements, beerSource, dayLabel, kegOption, kegStates } from '../lib/taps'
import { formatVolume } from '../lib/recipeDisplay'
import {
  Badge,
  Button,
  Confirm,
  Empty,
  ErrorBanner,
  Field,
  IconButton,
  Loading,
  Modal,
  PageTitle,
  SectionHeading,
} from '../components/ui'
import { KegDialog } from '../components/KegDialog'
import { useAuthoringDraft } from '../components/AuthoringDraft'
import { ActionsMenu, type ActionItem } from '../components/ActionsMenu'
import './taps.scss'

export default function Taps() {
  const hub = useHub()
  const resource = useResource<TapList>('/taps', 30000)
  const list = resource.data
  const [setup, setSetup] = useState(false)
  const [changing, setChanging] = useState<{ tap: number; current?: Keg } | null>(null)
  const [editing, setEditing] = useState<Keg | 'new' | null>(null)
  const [removing, setRemoving] = useState<Keg | null>(null)
  const [busy, setBusy] = useState(false)
  if (!list)
    return resource.error ? (
      <ErrorBanner message={resource.error} retry={resource.reload} />
    ) : (
      <Loading label="Loading the tap list…" />
    )
  const stored = list.kegs.filter((keg) => keg.state === 'conditioning' || keg.state === 'ready')
  const finished = list.kegs.filter((keg) => keg.state === 'finished')
  const addKeg = () => setEditing('new')
  const actions: ActionItem[] = [{ label: 'Add a keg', icon: <Plus size={16} />, onSelect: addKeg }]
  if (list.taps)
    actions.push(
      {
        label: 'Tap settings',
        icon: <Settings2 size={16} />,
        onSelect: () => setSetup(true),
      },
      { label: 'Change board look', icon: <Palette size={16} />, href: '#/taps/design' }
    )
  if (list.guest_board)
    actions.push({
      label: 'Guest board',
      icon: <ExternalLink size={16} />,
      href: '#/board',
      target: '_blank',
    })
  async function remove() {
    if (!removing) return
    setBusy(true)
    try {
      await api(`/kegs/${removing.id}?revision=${removing.revision}`, { method: 'DELETE' })
      deleteAuthoringDrafts({ scope: 'keg', record: removing.id, demo: hub.session?.demo })
      hub.notify('Keg removed.')
    } catch (error) {
      hub.notify(errorMessage(error), 'error')
    } finally {
      setBusy(false)
      setRemoving(null)
      resource.reload()
    }
  }
  const row = (keg: Keg) => (
    <KegRow
      key={keg.id}
      keg={keg}
      onEdit={() => setEditing(keg)}
      onRemove={() => setRemoving(keg)}
    />
  )
  return (
    <>
      <PageTitle
        eyebrow="FROM KEG TO GLASS"
        title="The tap list."
        actions={
          actions.length > 1 ? (
            <ActionsMenu items={actions} />
          ) : (
            <Button onClick={addKeg}>
              <Plus size={16} />
              Add a keg
            </Button>
          )
        }
      />
      <ErrorBanner message={resource.error} retry={resource.reload} />
      {list.taps ? (
        <ol className="tap-grid">
          {Array.from({ length: list.taps }, (_, index) => {
            const tap = index + 1
            const current = list.kegs.find((keg) => keg.tap === tap)
            return (
              <li className="panel tap-card" key={tap} aria-label={`Tap ${tap}`}>
                <p className="eyebrow">TAP {tap}</p>
                {current ? (
                  <>
                    <h2>{current.name}</h2>
                    {beerSource(current) && <p>{beerSource(current)}</p>}
                    {beerMeasurements(current) && <p>{beerMeasurements(current)}</p>}
                    {current.tapped_at && <small>Tapped {dayLabel(current.tapped_at)}</small>}
                  </>
                ) : (
                  <h2 className="empty-tap">Empty</h2>
                )}
                <div className="tap-card-actions">
                  <Button variant="secondary" onClick={() => setChanging({ tap, current })}>
                    {current ? 'Change keg' : 'Put on a keg'}
                  </Button>
                  {current && (
                    <IconButton label={`Edit ${current.name}`} onClick={() => setEditing(current)}>
                      <Pencil size={16} />
                    </IconButton>
                  )}
                </div>
              </li>
            )
          })}
        </ol>
      ) : (
        <section className="panel">
          <Empty
            icon={<Beer size={26} />}
            title="No taps yet"
            description="Choose how many taps you have."
            action={<Button onClick={() => setSetup(true)}>Set up taps</Button>}
          />
        </section>
      )}
      <section className="panel">
        <SectionHeading title="Kegs not on tap" />
        {stored.length ? (
          <ul className="keg-list">{stored.map(row)}</ul>
        ) : (
          <p className="muted">No kegs are conditioning or ready.</p>
        )}
      </section>
      {!!finished.length && (
        <details className="panel finished-kegs">
          <summary>Finished kegs ({finished.length})</summary>
          <ul className="keg-list">{finished.map(row)}</ul>
        </details>
      )}
      {setup && (
        <TapSettings list={list} onClose={() => setSetup(false)} onSaved={resource.reload} />
      )}
      {changing && (
        <TapDialog
          {...changing}
          list={list}
          onClose={() => setChanging(null)}
          onSaved={resource.reload}
        />
      )}
      {editing && (
        <KegDialog
          keg={editing === 'new' ? undefined : editing}
          onClose={() => setEditing(null)}
          onSaved={resource.reload}
        />
      )}
      {removing && (
        <Confirm
          danger
          title={`Remove ${removing.name}?`}
          description={`This deletes the keg and its notes.${removing.brew_id ? ' The brew stays in the journal.' : ''}`}
          label="Remove keg"
          busy={busy}
          onConfirm={() => void remove()}
          onClose={() => setRemoving(null)}
        />
      )}
    </>
  )
}

function KegRow({ keg, onEdit, onRemove }: { keg: Keg; onEdit: () => void; onRemove: () => void }) {
  const details = [
    keg.label,
    keg.filled_on && `Filled ${dayLabel(keg.filled_on)}`,
    keg.finished_at && `Finished ${dayLabel(keg.finished_at)}`,
    keg.liters != null && formatVolume(keg.liters),
  ].filter(Boolean)
  return (
    <li>
      <div>
        <h3>{keg.name}</h3>
        {beerSource(keg) && <span>{beerSource(keg)}</span>}
        {!!details.length && <small>{details.join(' · ')}</small>}
        {keg.brew_id && (
          <a className="text-button" href={`#/history/${keg.brew_id}`}>
            Brew journal
          </a>
        )}
      </div>
      <Badge
        tone={keg.state === 'ready' ? 'green' : keg.state === 'finished' ? 'neutral' : 'copper'}
      >
        {kegStates[keg.state]}
      </Badge>
      <div className="keg-actions">
        <IconButton label={`Edit ${keg.name}`} onClick={onEdit}>
          <Pencil size={16} />
        </IconButton>
        <IconButton label={`Remove ${keg.name}`} onClick={onRemove}>
          <Trash2 size={16} />
        </IconButton>
      </div>
    </li>
  )
}

function tapSettingsFields(list: TapList) {
  return { name: list.name, taps: String(list.taps || 1), guestBoard: list.guest_board }
}
type TapSettingsEdits = Partial<ReturnType<typeof tapSettingsFields>>

function validTapSettingsEdits(value: unknown): value is TapSettingsEdits {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return false
  return Object.entries(value).every(([key, field]) =>
    key === 'guestBoard'
      ? typeof field === 'boolean'
      : (key === 'name' || key === 'taps') && typeof field === 'string'
  )
}

function TapSettings({
  list,
  onClose,
  onSaved,
}: {
  list: TapList
  onClose: () => void
  onSaved: () => void
}) {
  const hub = useHub()
  const [opened, setOpened] = useState(list)
  const baseline = tapSettingsFields(opened)
  const [form, setForm] = useState(baseline)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  // Recover only authored fields, so a name edit cannot reverse newer sharing settings.
  const edits: TapSettingsEdits = {}
  if (form.name !== baseline.name) edits.name = form.name
  if (form.taps !== baseline.taps) edits.taps = form.taps
  if (form.guestBoard !== baseline.guestBoard) edits.guestBoard = form.guestBoard
  const dirty = Object.keys(edits).length > 0
  const draft = useAuthoringDraft({
    scope: 'tap-settings',
    record: 'board',
    revision: opened.revision,
    value: edits,
    dirty,
    validate: validTapSettingsEdits,
    restore: (saved) => setForm({ ...baseline, ...saved }),
    discard: () => setForm(baseline),
  })
  function close() {
    if (pending) return
    draft.flush()
    onClose()
  }
  async function save(event: FormEvent) {
    event.preventDefault()
    if (pending || (!dirty && opened.taps > 0)) return
    setPending(true)
    setError('')
    try {
      await api('/taps', {
        method: 'PUT',
        body: {
          name: form.name,
          taps: Number(form.taps),
          guest_board: form.guestBoard,
          revision: opened.revision,
        },
      })
    } catch (error) {
      setError(errorMessage(error))
      if (error instanceof APIError && error.code === 'conflict') {
        // Keep the draft on its original revision and let the owner review the current settings.
        try {
          const latest = await api<TapList>('/taps')
          if (latest.revision !== opened.revision) {
            draft.flush()
            setOpened(latest)
            setForm(tapSettingsFields(latest))
            setError('Tap settings changed elsewhere. Review the current settings before saving.')
          }
          onSaved()
        } catch (refreshError) {
          setError(errorMessage(refreshError))
        }
      }
      setPending(false)
      return
    }
    draft.clear()
    hub.notify('Tap settings saved.')
    onClose()
    onSaved()
  }
  return (
    <Modal
      title={list.taps ? 'Tap settings' : 'Set up taps'}
      onClose={close}
      actions={
        <>
          <Button variant="secondary" onClick={close} disabled={pending}>
            Close
          </Button>
          <Button
            type="submit"
            form="tap-settings"
            disabled={pending || (!dirty && opened.taps > 0)}
          >
            {pending ? 'Saving…' : 'Save'}
          </Button>
        </>
      }
    >
      <ErrorBanner message={error} />
      {draft.notice}
      <form id="tap-settings" onSubmit={(event) => void save(event)}>
        <Field label="Number of taps">
          <input
            type="number"
            required
            min="1"
            max="24"
            value={form.taps}
            onChange={(event) => setForm({ ...form, taps: event.target.value })}
          />
        </Field>
        <Field label="Name on the guest board">
          <input
            maxLength={80}
            placeholder="On tap"
            value={form.name}
            onChange={(event) => setForm({ ...form, name: event.target.value })}
          />
        </Field>
        <label className="checkbox-row">
          <input
            type="checkbox"
            checked={form.guestBoard}
            onChange={(event) => setForm({ ...form, guestBoard: event.target.checked })}
          />
          <span>
            Show the guest board
            <small>Anyone who can reach this Hub can see it without signing in.</small>
          </span>
        </label>
      </form>
    </Modal>
  )
}

function TapDialog({
  tap,
  current,
  list,
  onClose,
  onSaved,
}: {
  tap: number
  current?: Keg
  list: TapList
  onClose: () => void
  onSaved: () => void
}) {
  const hub = useHub()
  // Keep the kegs that were reviewed. Saving checks the selected revision.
  const [ready] = useState(() => list.kegs.filter((keg) => keg.state === 'ready'))
  const [kegID, setKegID] = useState('')
  const [outcome, setOutcome] = useState('finished')
  const [pending, setPending] = useState(false)
  const [error, setError] = useState('')
  const next = ready.find((keg) => keg.id === kegID)
  async function save() {
    if (pending) return
    setPending(true)
    setError('')
    try {
      await api(`/taps/${tap}`, {
        method: 'PUT',
        body: {
          keg_id: next?.id || '',
          keg_revision: next?.revision || 0,
          current_keg_id: current?.id || '',
          ...(current && { current_keg: outcome, current_keg_revision: current.revision }),
        },
      })
    } catch (error) {
      if (error instanceof APIError && [404, 409].includes(error.status)) {
        // The dialog describes a tap that no longer matches.
        hub.notify(error.message, 'error')
        onClose()
        onSaved()
        return
      }
      setError(errorMessage(error))
      setPending(false)
      return
    }
    hub.notify(next ? `${next.name} is on tap ${tap}.` : `Tap ${tap} is empty.`)
    onClose()
    onSaved()
  }
  return (
    <Modal
      title={current ? `Change the keg on tap ${tap}` : `Put a keg on tap ${tap}`}
      onClose={() => {
        if (!pending) onClose()
      }}
      actions={
        <>
          <Button variant="secondary" onClick={onClose} disabled={pending}>
            Cancel
          </Button>
          <Button onClick={() => void save()} disabled={pending || (!next && !current)}>
            {pending ? 'Saving…' : next || !current ? 'Put on tap' : 'Take off tap'}
          </Button>
        </>
      }
    >
      <ErrorBanner message={error} />
      {current && (
        <Field label={`Current keg: ${current.name}`}>
          <select value={outcome} onChange={(event) => setOutcome(event.target.value)}>
            <option value="finished">Finished</option>
            <option value="ready">Still has beer</option>
          </select>
        </Field>
      )}
      <Field label={current ? 'Next keg' : 'Keg'}>
        <select value={next?.id || ''} onChange={(event) => setKegID(event.target.value)}>
          <option value="">{current ? 'Leave the tap empty' : 'Choose a keg'}</option>
          {ready.map((keg) => (
            <option key={keg.id} value={keg.id}>
              {kegOption(keg)}
            </option>
          ))}
        </select>
      </Field>
      {!ready.length && <p className="help-text">Mark a keg ready to put it on tap.</p>}
      {next && list.guest_board && (
        <div className="guest-preview">
          <p className="eyebrow">GUESTS WILL SEE</p>
          <h3>{next.name}</h3>
          {beerSource(next) && <p>{beerSource(next)}</p>}
          {next.description && <p>{next.description}</p>}
          {beerMeasurements(next) && <p>{beerMeasurements(next)}</p>}
        </div>
      )}
    </Modal>
  )
}
