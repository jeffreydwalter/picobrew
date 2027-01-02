import { useState, type FormEvent } from 'react'
import { useHub, useResource } from '../context'
import { api, errorMessage } from '../lib/api'
import type { FirmwareSettings } from '../types'
import { useAuthoringDraft } from './AuthoringDraft'
import { Button, ErrorBanner, Field } from './ui'

const defaultSource: FirmwareSettings = {
  repository: 'jeffreydwalter/picobrew',
  ref: '',
}

// Store only public GitHub locations and branch/tag names. URLs pasted with
// user information, query strings or fragments can contain credentials.
function draftSource(value: FirmwareSettings): FirmwareSettings {
  return {
    repository: /^(?:https:\/\/github\.com\/)?[\w.-]*(?:\/[\w.-]*\/?)?$/i.test(value.repository)
      ? value.repository
      : '',
    ref: /^[\w.+/-]*$/.test(value.ref) ? value.ref : '',
  }
}

function isSourceDraft(value: unknown): value is FirmwareSettings {
  if (!value || typeof value !== 'object' || !('repository' in value) || !('ref' in value))
    return false
  if (typeof value.repository !== 'string' || typeof value.ref !== 'string') return false
  const safe = draftSource({ repository: value.repository, ref: value.ref })
  return safe.repository === value.repository && safe.ref === value.ref
}

export function FirmwareManager() {
  const hub = useHub()
  const settings = useResource<FirmwareSettings>('/firmware/settings')
  const baseline = settings.data ?? defaultSource
  const [edited, setEdited] = useState<FirmwareSettings | null>(null)
  const source = edited ?? baseline
  const sourceDirty = source.repository !== baseline.repository || source.ref !== baseline.ref
  const [sourceSaving, setSourceSaving] = useState(false)
  const [sourceError, setSourceError] = useState('')
  function editSource(next: FirmwareSettings) {
    setEdited(next)
    setSourceError('')
  }
  const safe = draftSource(source)
  const draft = useAuthoringDraft({
    scope: 'hub-settings',
    record: 'firmware-source',
    revision: JSON.stringify(draftSource(baseline)),
    enabled: !!settings.data,
    value: safe,
    dirty: sourceDirty,
    restore: (value) => editSource({ repository: value.repository, ref: value.ref }),
    discard: () => setEdited(null),
    validate: isSourceDraft,
  })
  async function saveSource(event: FormEvent) {
    event.preventDefault()
    if (!settings.data || settings.loading || sourceSaving) return
    setSourceSaving(true)
    setSourceError('')
    try {
      const result = await api<FirmwareSettings>('/firmware/settings', {
        method: 'PUT',
        body: source,
      })
      draft.clear()
      settings.setData(result)
      setEdited(null)
      hub.notify('Firmware source saved.')
    } catch (error) {
      setSourceError(errorMessage(error))
    } finally {
      setSourceSaving(false)
    }
  }
  return (
    <div className="firmware-manager">
      <form onSubmit={saveSource}>
        <Field label="GitHub repository" hint="owner/repository">
          <input
            value={source.repository}
            required
            disabled={sourceSaving || !settings.data}
            onChange={(event) => editSource({ ...source, repository: event.target.value })}
          />
        </Field>
        <Field label="Branch or tag" hint="Leave blank to use the repository's default branch.">
          <input
            value={source.ref}
            placeholder="Default branch"
            disabled={sourceSaving || !settings.data}
            onChange={(event) => editSource({ ...source, ref: event.target.value })}
          />
        </Field>
        {draft.notice}
        {(source.repository !== safe.repository || source.ref !== safe.ref) && (
          <p className="help-text">
            Only public GitHub locations and simple branch or tag names are kept in this browser.
            Re-enter other values if you leave before saving.
          </p>
        )}
        <div className="inline-actions">
          <Button
            type="submit"
            variant="secondary"
            disabled={!settings.data || settings.loading || !sourceDirty || sourceSaving}
          >
            {sourceSaving ? 'Saving source…' : 'Save source'}
          </Button>
        </div>
        <ErrorBanner
          message={sourceError || settings.error}
          retry={settings.error ? settings.reload : undefined}
        />
      </form>
    </div>
  )
}
