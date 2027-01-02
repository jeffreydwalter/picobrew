import { commandID } from './api'
import { containsCredentialMaterial } from './draftPrivacy'

export type DraftTarget = { scope: string; record: string; demo?: boolean }
export type DraftStorage = { storage: Storage; target: DraftTarget }
export type StoredDraft<T> = { id: string; revision: string; value: T; updatedAt: number }

function ownerPrefix(demo: boolean): string {
  return 'picobrew:authoring:v1:' + (demo ? 'demo:' : 'owner:')
}

// localStorage already separates Hub origins. Keep the simulator and live owner
// separate, even when the browser visits both on the same origin.
export function draftPrefix(target: DraftTarget): string {
  return ownerPrefix(!!target.demo) + JSON.stringify([target.scope, target.record]) + ':'
}

const memory = new Map<string, string>()
export const draftMemoryStorage: Storage = {
  get length() {
    return memory.size
  },
  clear: () => memory.clear(),
  getItem: (key: string) => memory.get(key) ?? null,
  key: (index: number) => Array.from(memory.keys())[index] ?? null,
  removeItem: (key: string) => {
    memory.delete(key)
  },
  setItem: (key: string, value: string) => {
    memory.set(key, value)
  },
}

function purgePrefix(prefix: string): boolean {
  let complete = true
  for (const getStorage of [
    () => draftMemoryStorage,
    () => window.sessionStorage,
    () => window.localStorage,
  ]) {
    try {
      const storage = getStorage()
      for (let index = storage.length - 1; index >= 0; index--) {
        const key = storage.key(index)
        if (key?.startsWith(prefix)) storage.removeItem(key)
      }
    } catch {
      // Try every storage area, including when the property getter denies access.
      complete = false
    }
  }
  return complete
}

export function clearOwnerAuthoringDrafts(demo: boolean): boolean {
  const complete = purgePrefix(ownerPrefix(demo))
  window.dispatchEvent(new CustomEvent('hub:clear-authoring-drafts', { detail: { demo } }))
  return complete
}

const deletedRecordKey = 'picobrew:authoring:deleted-record'

function purgeRecord(target: DraftTarget) {
  const complete = purgePrefix(draftPrefix(target))
  window.dispatchEvent(new CustomEvent('hub:delete-authoring-drafts', { detail: target }))
  return complete
}

// A deleted resource can have a tab-local recovery copy in another open tab.
if (typeof window !== 'undefined')
  window.addEventListener('storage', (event) => {
    if (event.key !== deletedRecordKey || !event.newValue) return
    try {
      const target: Partial<DraftTarget> = JSON.parse(event.newValue)
      if (
        typeof target.scope === 'string' &&
        typeof target.record === 'string' &&
        typeof target.demo === 'boolean'
      )
        purgeRecord({ demo: target.demo, scope: target.scope, record: target.record })
    } catch {
      /* A malformed notification does not identify a resource to delete. */
    }
  })

export function deleteAuthoringDrafts(target: DraftTarget): boolean {
  const complete = purgeRecord({ ...target, demo: !!target.demo })
  try {
    window.localStorage.setItem(
      deletedRecordKey,
      JSON.stringify({ ...target, demo: !!target.demo })
    )
    window.localStorage.removeItem(deletedRecordKey)
  } catch {
    /* Local recovery copies have already been cleared. */
  }
  return complete
}

export function newDraftId(): string {
  return commandID()
}

export function readDrafts<T>(storage: Storage, target: DraftTarget): StoredDraft<T>[] {
  const prefix = draftPrefix(target)
  const drafts: StoredDraft<T>[] = []
  for (let index = 0; index < storage.length; index++) {
    const key = storage.key(index)
    if (!key?.startsWith(prefix)) continue
    const raw = storage.getItem(key)
    if (raw === null) continue
    let entry
    try {
      entry = JSON.parse(raw)
    } catch {
      continue
    }
    if (
      entry !== null &&
      typeof entry === 'object' &&
      typeof entry.id === 'string' &&
      entry.id.length > 0 &&
      key === prefix + entry.id &&
      typeof entry.revision === 'string' &&
      Number.isFinite(entry.updatedAt) &&
      Object.hasOwn(entry, 'value') &&
      !containsCredentialMaterial(entry) &&
      !containsCredentialMaterial(target)
    ) {
      drafts.push(entry)
    }
  }
  return drafts.sort((a, b) => b.updatedAt - a.updatedAt || a.id.localeCompare(b.id))
}

export function writeDraft<T>(storage: Storage, target: DraftTarget, draft: StoredDraft<T>): void {
  // One atomic value per editing session: saving elsewhere never overwrites this tab's work.
  if (containsCredentialMaterial(draft) || containsCredentialMaterial(target))
    throw new TypeError('Draft contains credential material.')
  if (draft.value === undefined) throw new TypeError('Draft must contain a value.')
  storage.setItem(draftPrefix(target) + draft.id, JSON.stringify(draft))
}

export function removeDraft(storage: Storage, target: DraftTarget, id: string): void {
  storage.removeItem(draftPrefix(target) + id)
}

export type DraftLocation = 'browser' | 'tab' | 'memory'

export function authoringStores(): [DraftLocation, Storage][] {
  const areas: [DraftLocation, Storage][] = []
  try {
    areas.push(['browser', window.localStorage])
  } catch {
    /* Some browsers deny access to the property itself. */
  }
  try {
    areas.push(['tab', window.sessionStorage])
  } catch {
    /* Recovery is still possible within this document. */
  }
  areas.push(['memory', draftMemoryStorage])
  return areas
}

// New copies and generated recipes can be reached from the library even if their
// original browser-history entry is gone. Return only verified entries for this scope.
export function listAuthoringDrafts<T>(
  demo: boolean,
  scope: string
): (StoredDraft<T> & { record: string })[] {
  const prefix = ownerPrefix(demo)
  const found = new Map<string, StoredDraft<T> & { record: string }>()
  for (const [, storage] of authoringStores()) {
    try {
      const records = new Set<string>()
      for (let i = 0; i < storage.length; i++) {
        const key = storage.key(i)
        if (!key?.startsWith(prefix)) continue
        const tail = key.lastIndexOf(']:')
        if (tail < prefix.length) continue
        try {
          const pair: unknown = JSON.parse(key.slice(prefix.length, tail + 1))
          if (
            Array.isArray(pair) &&
            pair.length === 2 &&
            pair[0] === scope &&
            typeof pair[1] === 'string'
          )
            records.add(pair[1])
        } catch {
          /* Ignore unrelated or malformed entries. */
        }
      }
      for (const record of records) {
        for (const draft of readDrafts<T>(storage, { demo, scope, record })) {
          const id = JSON.stringify([record, draft.id])
          if ((found.get(id)?.updatedAt ?? -Infinity) < draft.updatedAt)
            found.set(id, { ...draft, record })
        }
      }
    } catch {
      /* Indexed storage can also be unavailable. */
    }
  }
  return Array.from(found.values()).sort((a, b) => b.updatedAt - a.updatedAt)
}
