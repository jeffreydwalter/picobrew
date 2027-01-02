import { useEffect, useRef, useState } from 'react'
import { useHub, useResource } from '../context'
import { api, errorMessage } from '../lib/api'
import { liveReadingsStatus } from '../lib/utils'
import type { Device, Telemetry } from '../types'
import { useAuthoringDraft } from './AuthoringDraft'
import { Button, ErrorBanner, Field } from './ui'

type ConnectionFields = Pick<Telemetry, 'enabled' | 'host' | 'port'>

function fields(value?: Partial<ConnectionFields>): ConnectionFields {
  return { enabled: value?.enabled ?? false, host: value?.host || '', port: value?.port || 8080 }
}

// Receivers accept hostnames or IPv4 addresses. A pasted URL can contain credentials.
function draftHost(host: string) {
  return /^[a-z\d.-]*$/i.test(host) ? host : ''
}

function isConnectionDraft(value: unknown): value is ConnectionFields {
  if (!value || typeof value !== 'object') return false
  const v = value as Partial<ConnectionFields>
  return (
    typeof v.enabled === 'boolean' &&
    typeof v.host === 'string' &&
    v.host.length <= 127 &&
    draftHost(v.host) === v.host &&
    Number.isFinite(v.port)
  )
}

export function HubConnectionSettings({ device }: { device: Device }) {
  if (device.adapter !== 'pico-standalone') {
    return <p className="help-text">Live readings stay in this Hub for virtual brewers.</p>
  }
  return <ConnectionForm key={device.id} device={device} />
}

function ConnectionForm({ device }: { device: Device }) {
  const hub = useHub()
  const connection = useResource<Telemetry>(`/devices/${device.id}/telemetry`)
  const [form, setForm] = useState<ConnectionFields>(() => fields(device.telemetry))
  const [status, setStatus] = useState<Partial<Telemetry> | undefined>(device.telemetry)
  const [loaded, setLoaded] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const dirty = useRef(false)
  const latestFleet = useRef(device.telemetry)
  const requestedWithFleet = useRef(device.telemetry)
  useEffect(() => {
    if (device.telemetry === latestFleet.current) return
    latestFleet.current = device.telemetry
    if (device.telemetry) {
      if (!dirty.current) setForm(fields(device.telemetry))
      setStatus(device.telemetry)
    }
  }, [device.telemetry])
  useEffect(() => {
    if (!connection.data) return
    if (latestFleet.current === requestedWithFleet.current) {
      if (!dirty.current) setForm(fields(connection.data))
      setStatus(connection.data)
    }
    setLoaded(true)
  }, [connection.data])

  function reload() {
    requestedWithFleet.current = latestFleet.current
    connection.reload()
  }

  function edit(next: ConnectionFields) {
    dirty.current = JSON.stringify(next) !== JSON.stringify(baseline)
    if (!dirty.current) draft.clear()
    setForm(next)
    setError('')
  }

  const baseline = fields(status)
  const baselineReady =
    loaded ||
    (typeof status?.enabled === 'boolean' &&
      typeof status.host === 'string' &&
      typeof status.port === 'number')
  const draft = useAuthoringDraft({
    scope: 'receiver-settings',
    record: device.id,
    revision: JSON.stringify({ ...baseline, host: draftHost(baseline.host) }),
    value: { ...form, host: draftHost(form.host) },
    // Fetch the current receiver before recovering a previous visit. A user who
    // edits the fleet's snapshot during that fetch can still leave immediately.
    enabled: loaded || (dirty.current && baselineReady),
    dirty: dirty.current,
    restore: (value: ConnectionFields) =>
      edit({ enabled: value.enabled, host: value.host, port: value.port }),
    discard: () => edit(baseline),
    validate: isConnectionDraft,
  })

  async function save(useHubReceiver = false) {
    if (busy || connection.loading || !loaded) return
    setBusy(true)
    setError('')
    try {
      const result = await api<Telemetry>(`/devices/${device.id}/telemetry`, {
        method: 'PUT',
        body: useHubReceiver ? { mode: 'automatic' } : form,
      })
      setForm(fields(result))
      setStatus(result)
      dirty.current = false
      draft.clear()
      await hub.refresh()
      hub.notify('Connection saved.')
    } catch (error) {
      setError(errorMessage(error))
    } finally {
      setBusy(false)
    }
  }

  return (
    <section className="settings-row compact" aria-label="Live readings">
      <div>
        <h3>Live readings</h3>
      </div>
      <div className="settings-fields">
        <form
          onSubmit={(event) => {
            event.preventDefault()
            void save()
          }}
        >
          <div className="form-grid">
            <Field label="Receiver host">
              <input
                value={form.host}
                required={form.enabled}
                maxLength={127}
                disabled={busy || !baselineReady}
                onChange={(event) => edit({ ...form, host: event.target.value })}
              />
            </Field>
            <Field label="Receiver port">
              <input
                type="number"
                min="1"
                max="65535"
                required
                value={form.port}
                disabled={busy || !baselineReady}
                onChange={(event) => edit({ ...form, port: Number(event.target.value) })}
              />
            </Field>
          </div>
          <label className="check-field">
            <input
              type="checkbox"
              checked={form.enabled}
              disabled={busy || !baselineReady}
              onChange={(event) => edit({ ...form, enabled: event.target.checked })}
            />
            Send live readings
          </label>
          <div className="inline-actions">
            <Button type="submit" disabled={busy || connection.loading || !loaded}>
              {busy ? 'Saving…' : 'Save connection'}
            </Button>
            {device.model === 'picoferm' && (
              <Button
                type="button"
                variant="secondary"
                disabled={busy || connection.loading || !loaded}
                onClick={() => void save(true)}
              >
                Use this Hub
              </Button>
            )}
          </div>
          {draft.notice}
          {form.host !== draftHost(form.host) && (
            <p className="help-text">
              Enter a hostname or IPv4 address to include it in the draft.
            </p>
          )}
          {!dirty.current && (connection.loading || !connection.error) && (
            <p className="help-text" role="status">
              {connection.loading
                ? 'Loading saved connection…'
                : (device.model === 'picoferm' && status?.message) || liveReadingsStatus(status)}
            </p>
          )}
          <ErrorBanner
            message={error || connection.error}
            retry={connection.error ? reload : undefined}
          />
        </form>
      </div>
    </section>
  )
}
