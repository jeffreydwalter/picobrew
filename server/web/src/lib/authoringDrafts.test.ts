// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  clearOwnerAuthoringDrafts,
  deleteAuthoringDrafts,
  draftMemoryStorage,
  listAuthoringDrafts,
  draftPrefix,
  newDraftId,
  readDrafts,
  removeDraft,
  writeDraft,
} from './authoringDrafts'

const target = { scope: 'recipe', record: 'new' }
function draft(value: string, updatedAt: number) {
  return { id: newDraftId(), revision: '3', value, updatedAt }
}
afterEach(() => {
  vi.restoreAllMocks()
  localStorage.clear()
  sessionStorage.clear()
  draftMemoryStorage.clear()
})

describe('authoring drafts in browser storage', () => {
  it('preserves concurrent writers and removes only the selected draft', () => {
    const first = draft('First tab', 1)
    const second = draft('Second tab', 2)
    writeDraft(localStorage, target, first)
    writeDraft(localStorage, target, second)
    expect(readDrafts(localStorage, target)).toEqual([second, first])
    const updated = { ...first, value: 'First tab edited', updatedAt: 3 }
    writeDraft(localStorage, target, updated)
    expect(readDrafts(localStorage, target)).toEqual([updated, second])
    removeDraft(localStorage, target, first.id)
    expect(readDrafts(localStorage, target)).toEqual([second])
  })

  it('isolates similar scope and record names, including punctuation', () => {
    const a = { scope: 'recipe:other', record: 'id' }
    const b = { scope: 'recipe', record: 'other:id' }
    const entry = draft('Recipe', 1)
    writeDraft(localStorage, a, entry)
    expect(readDrafts(localStorage, b)).toEqual([])
    removeDraft(localStorage, b, entry.id)
    expect(readDrafts(localStorage, a)).toEqual([entry])
  })

  it('recovers valid entries beside corrupt ones without deleting stored bytes', () => {
    const prefix = draftPrefix(target)
    const entry = draft('Valid draft', 1)
    writeDraft(localStorage, target, entry)
    localStorage.setItem(prefix + 'invalid', '{')
    localStorage.setItem(prefix + 'wrong-key', JSON.stringify(entry))
    localStorage.setItem(
      prefix + 'missing-value',
      '{"id":"missing-value","revision":"3","updatedAt":1}'
    )
    expect(readDrafts(localStorage, target)).toEqual([entry])
    expect(localStorage.length).toBe(4)
  })

  it('lists only the requested creation scope and mode, with the newest copy from each store', () => {
    const copyTarget = { demo: true, scope: 'recipe', record: 'copy-one' }
    const copy = draft('First', 1)
    writeDraft(localStorage, copyTarget, copy)
    writeDraft(sessionStorage, copyTarget, { ...copy, value: 'Updated', updatedAt: 2 })
    writeDraft(localStorage, { ...copyTarget, demo: false }, draft('Unrelated live data', 3))
    expect(listAuthoringDrafts(true, 'recipe')).toEqual([
      { ...copy, record: 'copy-one', updatedAt: 2, value: 'Updated' },
    ])
  })

  it('clears all copies and pointers only for the requested resource or signed-out owner', () => {
    for (const storage of [localStorage, sessionStorage, draftMemoryStorage]) {
      for (const demo of [true, false]) {
        for (const record of ['remove', 'keep']) {
          const target = { demo, scope: 'test', record }
          writeDraft(storage, target, draft(record, 1))
          storage.setItem(draftPrefix(target) + '@tab', 'pointer')
        }
      }
      storage.setItem('other-app', 'retained')
    }
    deleteAuthoringDrafts({ scope: 'test', record: 'remove', demo: true })
    clearOwnerAuthoringDrafts(false)
    for (const storage of [localStorage, sessionStorage, draftMemoryStorage]) {
      expect(readDrafts(storage, { demo: true, scope: 'test', record: 'remove' })).toHaveLength(0)
      expect(readDrafts(storage, { demo: true, scope: 'test', record: 'keep' })).toHaveLength(1)
      expect(readDrafts(storage, { demo: false, scope: 'test', record: 'keep' })).toHaveLength(0)
      expect(storage.getItem(draftPrefix({ scope: 'test', record: 'keep' }) + '@tab')).toBeNull()
      expect(storage.getItem('other-app')).toBe('retained')
    }
  })

  it('rejects recognizable credentials in form values, revisions and encoded route identifiers', () => {
    const text = 'Authorization: Bearer example-test-value'
    expect(() => writeDraft(localStorage, target, draft(text, 1))).toThrow('credential')
    expect(() => writeDraft(localStorage, target, { ...draft('ok', 1), revision: text })).toThrow(
      'credential'
    )
    expect(() =>
      writeDraft(localStorage, { ...target, record: encodeURIComponent(text) }, draft('ok', 1))
    ).toThrow('credential')
    expect(localStorage.length).toBe(0)
  })

  it('reports a failed write and keeps the previous snapshot', () => {
    const entry = draft('Before quota exceeded', 1)
    writeDraft(localStorage, target, entry)
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('Storage quota exceeded', 'QuotaExceededError')
    })
    expect(() => writeDraft(localStorage, target, { ...entry, value: 'Too large' })).toThrow()
    expect(readDrafts(localStorage, target)).toEqual([entry])
  })

  it('distinguishes inaccessible storage from an empty result', () => {
    writeDraft(localStorage, target, draft('Cannot read', 1))
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new DOMException('Access denied', 'SecurityError')
    })
    expect(() => readDrafts(localStorage, target)).toThrow('Access denied')
  })
})
