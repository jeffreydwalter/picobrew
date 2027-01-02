import { useContext, useLayoutEffect, useMemo, useReducer, useRef } from 'react'
import { HubContext } from '../context'
import { containsCredentialMaterial } from '../lib/draftPrivacy'
import {
  authoringStores,
  draftPrefix,
  newDraftId,
  readDrafts,
  removeDraft,
  writeDraft,
  type DraftLocation,
  type DraftTarget,
  type StoredDraft,
} from '../lib/authoringDrafts'
import { Button } from './ui'
import './authoring-draft.scss'

type DraftOptions<T> = {
  scope: string
  record: string
  revision: string | number
  value: T
  dirty: boolean
  restore: (value: T) => void
  discard?: () => void
  validate?: (value: unknown) => boolean
  enabled?: boolean
}

type Candidate<T> = StoredDraft<T> & { location: DraftLocation }
type DraftSession<T> = {
  target: DraftTarget
  revision: string
  writer: string
  active?: Candidate<T>
  candidates: Candidate<T>[]
  wasDirty?: boolean
  ignoredValue?: string
  revoked: boolean
  mounted: boolean
}

function candidates<T>(target: DraftTarget, validate?: (value: unknown) => boolean) {
  const result = new Map<string, Candidate<T>>()
  for (const [location, storage] of authoringStores()) {
    try {
      for (const entry of readDrafts<T>(storage, target)) {
        if (validate) {
          try {
            if (!validate(entry.value)) continue
          } catch {
            continue
          }
        }
        if ((result.get(entry.id)?.updatedAt ?? -Infinity) < entry.updatedAt) {
          result.set(entry.id, { ...entry, location })
        }
      }
    } catch {
      /* Other storage areas can still hold recoverable drafts. */
    }
  }
  return Array.from(result.values()).sort((a, b) => b.updatedAt - a.updatedAt)
}

// A pointer is only a hint for the last draft in this tab. The pointer is never
// a writer ID: a duplicated browser tab must branch on its first actual edit.
function tabPointer(target: DraftTarget, set?: string) {
  const key = draftPrefix(target) + '@tab'
  let selected: string | undefined
  for (const [location, storage] of authoringStores()) {
    if (location === 'browser') continue
    try {
      if (set !== undefined) storage.setItem(key, set)
      else selected ??= storage.getItem(key) ?? undefined
    } catch {
      /* Use the in-document pointer if session storage is unavailable. */
    }
  }
  return selected
}

// A live writer owns its copy until the editor closes. An independently opened
// or duplicated tab can restore that content, but edits in it must get a new ID.
function lease(
  target: DraftTarget,
  id: string,
  writer: string,
  mode: 'read' | 'claim' | 'release'
) {
  const key = draftPrefix(target) + '@open:' + id
  let foreign = false
  for (const [, storage] of authoringStores()) {
    try {
      const owner = storage.getItem(key)
      if (owner && owner !== writer) foreign = true
      if (mode === 'claim') storage.setItem(key, writer)
      if (mode === 'release' && owner === writer) storage.removeItem(key)
    } catch {
      /* Ownership in any available area is sufficient. */
    }
  }
  return foreign
}

function removeSnapshot<T>(target: DraftTarget, entry: Candidate<T>) {
  for (const [, storage] of authoringStores()) {
    try {
      const raw = storage.getItem(draftPrefix(target) + entry.id)
      if (raw === null) continue
      const snapshot: StoredDraft<T> = JSON.parse(raw)
      // A save completing after navigation only clears the submitted version.
      if (snapshot.updatedAt <= entry.updatedAt) removeDraft(storage, target, entry.id)
    } catch {
      /* Retain inaccessible copies for a later recovery. */
    }
  }
}

export function useAuthoringDraft<T>(options: DraftOptions<T>) {
  const hub = useContext(HubContext)
  const enabled = (options.enabled ?? true) && !!hub?.session?.authenticated
  const demo = !!hub?.session?.demo
  const { scope, record } = options
  const revision = String(options.revision)
  const privateInput =
    enabled && containsCredentialMaterial([scope, record, revision, options.value])
  const session = useMemo<DraftSession<T>>(
    () => ({
      target: { scope, record, demo },
      revision,
      writer: newDraftId(),
      candidates: [],
      revoked: false,
      mounted: false,
    }),
    [scope, record, demo, revision, enabled]
  )
  const latest = useRef(options)
  const deferred = useRef(false)
  const prior = useRef<DraftSession<T> | undefined>(undefined)
  const [, render] = useReducer((n: number) => n + 1, 0)

  function refresh() {
    session.candidates = candidates<T>(session.target, latest.current.validate).filter(
      (entry) => entry.id !== session.active?.id
    )
    if (session.mounted) render()
  }

  function select(source: Candidate<T>) {
    if (session.active) lease(session.target, session.active.id, session.writer, 'release')
    session.writer = newDraftId()
    let entry = source
    if (lease(session.target, source.id, session.writer, 'read')) {
      // Leave the open editor's snapshot intact, even if sessionStorage was
      // copied by the browser together with the tab.
      const fork = {
        id: newDraftId(),
        value: source.value,
        revision: source.revision,
        updatedAt: Date.now(),
      }
      for (const [location, storage] of authoringStores()) {
        try {
          writeDraft(storage, session.target, fork)
          entry = { ...fork, location }
          break
        } catch {
          /* Try a less durable storage area. */
        }
      }
    }
    session.active = entry
    session.ignoredValue = JSON.stringify(latest.current.value)
    lease(session.target, entry.id, session.writer, 'claim')
    tabPointer(session.target, entry.id)
    latest.current.restore(entry.value)
    refresh()
  }

  function flush(force = false) {
    if (
      !enabled ||
      !session.mounted ||
      session.revoked ||
      containsCredentialMaterial([scope, record, revision, latest.current.value])
    )
      return
    const { value, dirty, validate } = latest.current
    const serialized = JSON.stringify(value)
    const becameClean = !dirty && session.wasDirty
    session.wasDirty = dirty
    if (becameClean && session.active) {
      lease(session.target, session.active.id, session.writer, 'release')
      removeSnapshot(session.target, session.active)
      session.active = undefined
      session.ignoredValue = undefined
      refresh()
    }
    if (!dirty || serialized === session.ignoredValue || (validate && !validate(value))) return
    session.ignoredValue = undefined
    const previous = session.active
    if (!force && previous?.revision === revision && JSON.stringify(previous.value) === serialized)
      return
    const entry = {
      id: session.writer,
      revision,
      value,
      updatedAt: Math.max(Date.now(), (previous?.updatedAt ?? 0) + 1),
    }
    for (const [location, storage] of authoringStores()) {
      try {
        writeDraft(storage, session.target, entry)
      } catch {
        continue
      }
      // An already-restored draft now belongs to this editing session. Replace
      // its exact old snapshot only after the new one has been stored.
      if (previous && previous.id !== entry.id) {
        lease(session.target, previous.id, session.writer, 'release')
        removeSnapshot(session.target, previous)
      }
      if (previous?.id !== entry.id) lease(session.target, entry.id, session.writer, 'claim')
      session.active = { ...entry, location }
      session.ignoredValue = undefined
      tabPointer(session.target, entry.id)
      if (!previous || previous.location !== location || previous.id !== entry.id) refresh()
      return
    }
  }

  useLayoutEffect(() => {
    latest.current = options
    if (!enabled) {
      deferred.current = true
      return
    }
    const alreadyEditing = deferred.current && options.dirty
    deferred.current = false
    session.mounted = true
    const before = prior.current
    prior.current = session
    const drafts = candidates<T>(session.target, options.validate)
    const pointer = tabPointer(session.target)
    const matches = drafts.filter((d) => d.revision === revision)
    const saved =
      matches.find((d) => d.id === pointer) || (drafts.length === 1 ? matches[0] : undefined)
    if (saved && !alreadyEditing && !privateInput) select(saved)
    else {
      if (
        before &&
        before !== session &&
        before.active &&
        before.revision !== revision &&
        draftPrefix(before.target) === draftPrefix(session.target)
      ) {
        session.ignoredValue = JSON.stringify(options.value)
        options.discard?.()
      }
      session.candidates = drafts
      if (drafts.length) render()
    }
    const onStorage = (event: StorageEvent) => {
      if (event.key === null || event.key.startsWith(draftPrefix(session.target))) refresh()
    }
    const revoke = (event: Event) => {
      const target = (event as CustomEvent<Partial<DraftTarget>>).detail
      if (
        target.demo !== demo ||
        (target.scope !== undefined && (target.scope !== scope || target.record !== record))
      )
        return
      session.revoked = true
      session.active = undefined
      session.candidates = []
      latest.current.discard?.()
      render()
    }
    const release = () => {
      if (session.active) lease(session.target, session.active.id, session.writer, 'release')
    }
    const reclaim = (event: PageTransitionEvent) => {
      if (event.persisted && session.active && !session.revoked) select(session.active)
    }
    window.addEventListener('pagehide', release)
    window.addEventListener('pageshow', reclaim)
    window.addEventListener('storage', onStorage)
    window.addEventListener('hub:clear-authoring-drafts', revoke)
    window.addEventListener('hub:delete-authoring-drafts', revoke)
    return () => {
      release()
      session.mounted = false
      window.removeEventListener('pagehide', release)
      window.removeEventListener('pageshow', reclaim)
      window.removeEventListener('storage', onStorage)
      window.removeEventListener('hub:clear-authoring-drafts', revoke)
      window.removeEventListener('hub:delete-authoring-drafts', revoke)
    }
  }, [session])

  useLayoutEffect(() => {
    latest.current = options
    flush()
  })

  // Capture the submitted content in this render's handler. A later save
  // response must not erase typing that happened while the request was running.
  const submitted = privateInput ? undefined : JSON.stringify(options.value)
  const submittedEntry = session.active
  const clear = () => {
    const entry = session.active
    if (
      entry &&
      ((privateInput && entry === submittedEntry) || JSON.stringify(entry.value) === submitted)
    ) {
      lease(session.target, entry.id, session.writer, 'release')
      removeSnapshot(session.target, entry)
      session.active = undefined
      session.ignoredValue = submitted
      refresh()
    } else if (submittedEntry && JSON.stringify(submittedEntry.value) === submitted) {
      removeSnapshot(session.target, submittedEntry)
    }
  }
  const active = enabled ? session.active : undefined
  const status = privateInput ? 'paused' : (active?.location ?? 'clean')
  const alternatives = enabled ? session.candidates : []
  const notice =
    privateInput || active || alternatives.length > 0 ? (
      <div className="authoring-draft">
        {privateInput && (
          <p role="status">Draft recovery is paused while this form contains credentials.</p>
        )}
        {active && !privateInput && (
          <div className="inline-actions">
            <span role="status">
              {status === 'browser'
                ? 'Draft saved on this browser.'
                : status === 'tab'
                  ? 'Draft kept in this tab. Browser storage is unavailable.'
                  : 'Draft kept on this page. Storage is unavailable. Keep this tab open until you save.'}
            </span>
            {status !== 'browser' && (
              <Button type="button" variant="secondary" onClick={() => flush(true)}>
                Retry draft storage
              </Button>
            )}
            {options.discard && (
              <Button
                type="button"
                variant="ghost"
                onClick={() => {
                  if (session.active) {
                    lease(session.target, session.active.id, session.writer, 'release')
                    removeSnapshot(session.target, session.active)
                  }
                  session.active = undefined
                  session.ignoredValue = JSON.stringify(latest.current.value)
                  latest.current.discard?.()
                  refresh()
                }}
              >
                Discard draft
              </Button>
            )}
          </div>
        )}
        {!privateInput &&
          alternatives.map((entry) => (
            <div key={entry.id} className="inline-actions">
              <span>
                {entry.revision !== revision ? 'Draft from an earlier version' : 'Another draft'} ·{' '}
                {new Date(entry.updatedAt).toLocaleString()}
              </span>
              <details className="authoring-draft-preview">
                <summary>Preview draft</summary>
                <pre>
                  {typeof entry.value === 'string'
                    ? entry.value
                    : JSON.stringify(entry.value, null, 2)}
                </pre>
              </details>
              <Button type="button" variant="secondary" onClick={() => select(entry)}>
                Restore draft
              </Button>
              <Button
                type="button"
                variant="ghost"
                onClick={() => {
                  removeSnapshot(session.target, entry)
                  refresh()
                }}
              >
                Discard this copy
              </Button>
            </div>
          ))}
      </div>
    ) : null
  return {
    clear,
    flush: () => flush(true),
    status,
    notice,
    needsRecovery: !active && alternatives.length > 0,
  }
}
