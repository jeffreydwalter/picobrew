import { useState } from 'react'
import { useHub, useResource } from '../context'
import { api, errorMessage } from '../lib/api'
import { isAccessory, preferenceFields } from '../lib/capabilities'
import type { DeviceSettings } from '../types'
import { Button, ErrorBanner, Field, Loading, Modal } from './ui'
import { PicoStillLink } from './PicoStillLink'
import { HubConnectionSettings } from './HubConnectionSettings'
import { useAuthoringDraft } from './AuthoringDraft'

const preferenceKeys = ['temperature_unit', 'language', 'auto_cycle', 'detailed_status'] as const
type Preferences = Partial<DeviceSettings>

function validPreference(key: string, value: unknown) {
  if (key === 'temperature_unit') return value === 'F' || value === 'C'
  if (key === 'language') return value === 'en' || value === 'es' || value === 'fr'
  return (key === 'auto_cycle' || key === 'detailed_status') && typeof value === 'boolean'
}

export function DevicePreferences({ id, onClose }: { id: string; onClose: () => void }) {
  return <PreferencesDialog key={id} id={id} onClose={onClose} />
}

function PreferencesDialog({ id, onClose }: { id: string; onClose: () => void }) {
  const hub = useHub()
  const device = hub.devices.find((item) => item.id === id)
  const declared = preferenceFields(device)
  const fields = preferenceKeys.filter((key) => declared.includes(key))
  const resource = useResource<Partial<DeviceSettings>>(
    device?.online && fields.length ? `/devices/${id}/settings` : null
  )
  const baseline: Preferences = Object.fromEntries(
    fields
      .filter((key) => validPreference(key, resource.data?.[key]))
      .map((key) => [key, resource.data?.[key]])
  )
  const [edits, setEdits] = useState<Preferences>({})
  const form = { ...baseline, ...edits }
  const changes = Object.fromEntries(
    fields.filter((key) => form[key] !== baseline[key]).map((key) => [key, form[key]])
  )
  const dirty = Object.keys(changes).length > 0
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const draft = useAuthoringDraft<Preferences>({
    scope: 'device-preferences',
    record: id,
    revision: JSON.stringify([fields, baseline]),
    value: changes,
    dirty,
    enabled: !!device?.online && !!resource.data && fields.length > 0,
    restore: setEdits,
    discard: () => setEdits({}),
    validate: (value) =>
      !!value &&
      typeof value === 'object' &&
      !Array.isArray(value) &&
      Object.entries(value).every(([key, entry]) => validPreference(key, entry)),
  })
  async function save() {
    if (busy || !dirty) return
    setBusy(true)
    setError('')
    try {
      const saved = await api<Preferences>(`/devices/${id}/settings`, {
        method: 'PATCH',
        body: changes,
      })
      draft.clear()
      resource.setData(saved)
      setEdits({})
      hub.notify('Device preferences saved.')
    } catch (error) {
      setError(errorMessage(error))
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      title={device && isAccessory(device) ? 'Device preferences' : 'Brewer preferences'}
      onClose={onClose}
      wide
    >
      <ErrorBanner message={error || resource.error} />
      {device?.online && resource.data && fields.length > 0 ? (
        <div className="settings-row compact">
          <div>
            <h3>Device preferences</h3>
            <p>Saved on the device.</p>
          </div>
          <div className="settings-fields">
            {draft.notice}
            <div className="form-grid">
              {fields.includes('temperature_unit') && (
                <Field label="Temperature unit">
                  <select
                    disabled={busy}
                    value={form.temperature_unit || 'F'}
                    onChange={(event) =>
                      setEdits({ ...edits, temperature_unit: event.target.value as 'F' | 'C' })
                    }
                  >
                    <option value="F">Fahrenheit (°F)</option>
                    <option value="C">Celsius (°C)</option>
                  </select>
                </Field>
              )}
              {fields.includes('language') && (
                <Field label="Front-panel language">
                  <select
                    disabled={busy}
                    value={form.language || 'en'}
                    onChange={(event) => setEdits({ ...edits, language: event.target.value })}
                  >
                    <option value="en">English</option>
                    <option value="es">Español</option>
                    <option value="fr">Français</option>
                  </select>
                </Field>
              )}
            </div>
            {fields.includes('auto_cycle') && (
              <label className="check-field">
                <input
                  type="checkbox"
                  disabled={busy}
                  checked={form.auto_cycle === true}
                  onChange={(event) => setEdits({ ...edits, auto_cycle: event.target.checked })}
                />
                Automatically cycle brew status screens
              </label>
            )}
            {fields.includes('detailed_status') && (
              <label className="check-field">
                <input
                  type="checkbox"
                  disabled={busy}
                  checked={form.detailed_status === true}
                  onChange={(event) =>
                    setEdits({ ...edits, detailed_status: event.target.checked })
                  }
                />
                Show detailed status
              </label>
            )}
            <Button disabled={busy || !dirty} onClick={() => void save()}>
              {busy ? 'Saving…' : 'Save preferences'}
            </Button>
          </div>
        </div>
      ) : resource.loading ? (
        <Loading />
      ) : fields.length ? (
        <p className="help-text">
          {device && isAccessory(device)
            ? 'Connect the device to change its preferences.'
            : 'Connect the machine to change its display preferences.'}
        </p>
      ) : null}
      {device?.model === 'z-series' && device.capabilities?.picostill_brewer_link_v1 && (
        <PicoStillLink brewer={device} />
      )}
      {device && <HubConnectionSettings device={device} />}
    </Modal>
  )
}
