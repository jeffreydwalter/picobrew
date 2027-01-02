import { useEffect, useRef, useState } from 'react'
import { Download } from 'lucide-react'
import { useHub } from '../context'
import { api, download, errorMessage } from '../lib/api'
import { listAuthoringDrafts } from '../lib/authoringDrafts'
import type { Profile } from '../types'
import { useAuthoringDraft } from '../components/AuthoringDraft'
import { AISettingsForm } from '../components/AISettingsForm'
import { FirmwareManager } from '../components/FirmwareManager'
import { Button, ErrorBanner, Field, PageTitle } from '../components/ui'
export default function Settings() {
  const hub = useHub()
  const [appearance, setAppearance] = useState(
    () => document.documentElement.dataset.appearance || 'system'
  )
  useEffect(() => {
    const observer = new MutationObserver(() =>
      setAppearance(document.documentElement.dataset.appearance || 'system')
    )
    observer.observe(document.documentElement, {
      attributes: true,
      attributeFilter: ['data-appearance'],
    })
    return () => observer.disconnect()
  }, [])
  function changeAppearance(value: string) {
    if (value === 'system') delete document.documentElement.dataset.appearance
    else document.documentElement.dataset.appearance = value
    setAppearance(value)
    try {
      if (value === 'system') localStorage.removeItem('hub-appearance')
      else localStorage.setItem('hub-appearance', value)
    } catch {
      /* The choice still applies for this page. */
    }
  }
  const firmwareSection = useRef<HTMLElement>(null)
  useEffect(() => {
    if (location.hash === '#/settings/firmware')
      firmwareSection.current?.scrollIntoView({ block: 'start' })
  }, [])
  return (
    <>
      <PageTitle
        eyebrow="MAKE IT YOUR BREWERY"
        title="Hub settings"
        description="Choose how your hub plans, displays and records your brews."
      />
      <div className="settings-sheet">
        <section className="settings-row">
          <div className="settings-description">
            <span className="section-index">01</span>
            <h2>Equipment calibration</h2>
            <p>Replace planning assumptions with measurements from your own equipment.</p>
          </div>
          <div className="settings-fields">{hub.profiles.length > 0 && <CalibrationForm />}</div>
        </section>
        <section className="settings-row">
          <div className="settings-description">
            <span className="section-index">02</span>
            <h2>Display preferences</h2>
            <p>Choose how readings appear in this browser.</p>
          </div>
          <div className="settings-fields">
            <Field label="Appearance">
              <select
                className="short-field"
                value={appearance}
                onChange={(event) => changeAppearance(event.target.value)}
              >
                <option value="system">Use system setting</option>
                <option value="light">Light</option>
                <option value="dark">Dark</option>
              </select>
            </Field>
            <Field label="Temperature unit">
              <select
                className="short-field"
                value={hub.unit}
                onChange={(event) => hub.setUnit(event.target.value as 'C' | 'F')}
              >
                <option value="F">Fahrenheit (°F)</option>
                <option value="C">Celsius (°C)</option>
              </select>
            </Field>
            <p className="help-text">
              This changes hub charts and readings. Individual machine preferences are available
              from each machine's control page.
            </p>
          </div>
        </section>
        <section className="settings-row">
          <div className="settings-description">
            <span className="section-index">03</span>
            <h2>Brew assistant</h2>
            <p>Optional AI help with recipe creation, live observations and post-brew analysis.</p>
          </div>
          <div className="settings-fields">
            <AISettingsForm />
          </div>
        </section>
        <section className="settings-row" ref={firmwareSection} aria-label="Firmware">
          <div className="settings-description">
            <span className="section-index">04</span>
            <h2>Firmware</h2>
            <p>Choose where the Hub checks for firmware versions.</p>
          </div>
          <div className="settings-fields">
            <FirmwareManager />
          </div>
        </section>
        <section className="settings-row">
          <div className="settings-description">
            <span className="section-index">05</span>
            <h2>Your data</h2>
            <p>A portable record of your recipes, equipment and brewing history.</p>
          </div>
          <div className="settings-fields">
            <h3>Export brewery data</h3>
            <p>
              Download recipes, revisions, machine records, brew sessions and their sensor samples
              as a ZIP archive.
            </p>
            <Button
              variant="secondary"
              onClick={async () => {
                try {
                  await download('/backup', 'picobrew-hub-export.zip')
                } catch (error) {
                  hub.notify(errorMessage(error), 'error')
                }
              }}
            >
              <Download size={16} />
              Download backup
            </Button>
            <p className="help-text">
              Account passwords and API credentials are excluded. Complete disaster recovery uses a
              private backup of the server's data directory, including its encryption key.
            </p>
          </div>
        </section>
      </div>
    </>
  )
}

function CalibrationForm() {
  const hub = useHub()
  const [id, setID] = useState(() => {
    if (!hub.session?.authenticated) return ''
    return (
      listAuthoringDrafts(hub.session.demo, 'equipment-calibration').find((draft) =>
        hub.profiles.some((profile) => profile.id === draft.record)
      )?.record ?? ''
    )
  })
  const selected = hub.profiles.find((profile) => profile.id === id) ?? hub.profiles[0]
  return (
    <>
      <Field label="Equipment model">
        <select value={selected?.id || ''} onChange={(event) => setID(event.target.value)}>
          {hub.profiles.map((profile) => (
            <option key={profile.id} value={profile.id}>
              {profile.name}
            </option>
          ))}
        </select>
      </Field>
      {selected && <CalibrationFields key={selected.id} selected={selected} />}
    </>
  )
}

function calibrationFields(profile: Profile) {
  return {
    batch_liters: profile.batch_liters,
    efficiency: profile.efficiency,
    max_grain_kg: profile.max_grain_kg,
    max_hop_slot_g: profile.max_hop_slot_g ?? 0,
  }
}

function CalibrationFields({ selected }: { selected: Profile }) {
  const hub = useHub()
  const [saved, setSaved] = useState(selected)
  useEffect(() => setSaved(selected), [selected])
  const baseline = calibrationFields(saved)
  const [edited, setForm] = useState<typeof baseline | null>(null)
  const form = edited ?? baseline
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const draft = useAuthoringDraft({
    scope: 'equipment-calibration',
    record: selected.id,
    revision: JSON.stringify(baseline),
    value: form,
    dirty: JSON.stringify(form) !== JSON.stringify(baseline),
    restore: setForm,
    discard: () => setForm(null),
    validate: (value) =>
      !!value &&
      typeof value === 'object' &&
      Object.keys(value).length === Object.keys(baseline).length &&
      Object.keys(baseline).every((key) => Number.isFinite(Reflect.get(value, key))),
  })
  async function save(reset = false) {
    setBusy(true)
    setError('')
    try {
      const profile = await api<Profile>(`/profiles/${selected.id}`, {
        method: reset ? 'DELETE' : 'PUT',
        ...(!reset ? { body: form } : {}),
      })
      draft.clear()
      setSaved(profile)
      setForm(null)
      await hub.refresh()
      hub.notify(reset ? 'Planning defaults restored.' : 'Equipment calibration saved.')
    } catch (error) {
      setError(errorMessage(error))
    } finally {
      setBusy(false)
    }
  }
  return (
    <>
      <div className="form-grid thirds">
        <Field label="Usable batch size (L)">
          <input
            type="number"
            disabled={busy}
            min="0.1"
            step="any"
            value={form.batch_liters}
            onChange={(event) => setForm({ ...form, batch_liters: Number(event.target.value) })}
          />
        </Field>
        <Field
          label="Planning efficiency (%)"
          hint="Use your measured efficiency when available; the default is an estimate."
        >
          <input
            type="number"
            disabled={busy}
            min="1"
            max="100"
            step="0.1"
            value={form.efficiency}
            onChange={(event) => setForm({ ...form, efficiency: Number(event.target.value) })}
          />
        </Field>
        <Field
          label="Grain capacity (kg)"
          hint="Use 0 for the model default, or enter a lower measured limit."
        >
          <input
            type="number"
            disabled={busy}
            min="0"
            step="any"
            value={form.max_grain_kg}
            onChange={(event) => setForm({ ...form, max_grain_kg: Number(event.target.value) })}
          />
        </Field>
        <Field
          label="Hop capacity per slot (g)"
          hint="Use the lower working limit for your insert and hop form. Zero restores the model default."
        >
          <input
            type="number"
            disabled={busy}
            min="0"
            step="any"
            value={form.max_hop_slot_g}
            onChange={(e) => setForm({ ...form, max_hop_slot_g: Number(e.target.value) })}
          />
        </Field>
      </div>
      <p className="help-text">
        {saved.user_configured
          ? 'Using your saved calibration values.'
          : 'Using starting defaults; efficiency is an estimate.'}{' '}
        These values apply to every machine of this model. Use measured values before relying on
        scaled recipes.
      </p>
      {(selected.notes || (selected.sources?.length ?? 0) > 0) && (
        <details className="profile-notes">
          <summary>Profile notes</summary>
          {selected.notes && <p>{selected.notes}</p>}
          {Boolean(selected.sources?.length) && (
            <>
              <h4>Published starting points</h4>
              <ul>
                {selected.sources!.map((source) => (
                  <li key={source.url}>
                    <a href={source.url} target="_blank" rel="noreferrer">
                      {source.label}
                    </a>
                    <p>{source.description}</p>
                  </li>
                ))}
              </ul>
            </>
          )}
        </details>
      )}
      {draft.notice}
      <ErrorBanner message={error} />
      <div className="inline-actions">
        <Button disabled={busy} onClick={() => void save()}>
          Save calibration
        </Button>
        <Button variant="ghost" disabled={busy} onClick={() => void save(true)}>
          Restore planning defaults
        </Button>
      </div>
    </>
  )
}
