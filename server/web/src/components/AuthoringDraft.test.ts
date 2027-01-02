// @vitest-environment jsdom
import { createElement as h, useState, type ChangeEvent } from 'react'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { HubContext, type HubState } from '../context'
import { readDrafts, writeDraft } from '../lib/authoringDrafts'
import { useAuthoringDraft } from './AuthoringDraft'

const scope = 'recipe-editor-test'
const saved = 'Saved recipe'
let record: string
let nextRecord = 0

type EditorProps = { label?: string; revision?: number; enabled?: boolean }
function Editor({ label = 'Name', revision = 1, enabled = true }: EditorProps) {
  const [value, setValue] = useState(saved)
  const [dirty, setDirty] = useState(false)
  const draft = useAuthoringDraft({
    scope,
    record,
    revision,
    enabled,
    value,
    dirty,
    restore: (next) => {
      setValue(next)
      setDirty(true)
    },
    discard: () => {
      setValue(saved)
      setDirty(false)
    },
  })
  return h(
    'section',
    null,
    h('input', {
      'aria-label': label,
      value,
      onChange: (event: ChangeEvent<HTMLInputElement>) => {
        setValue(event.currentTarget.value)
        setDirty(event.currentTarget.value !== saved)
      },
    }),
    draft.notice,
    h('button', { onClick: () => draft.clear() }, 'Finish ' + label)
  )
}
function editor(props: EditorProps = {}, authenticated = true) {
  const hub = { session: { authenticated, demo: false } } as HubState
  return h(HubContext.Provider, { value: hub }, h(Editor, props))
}
function field(label = 'Name') {
  return screen.getByRole('textbox', { name: label }) as HTMLInputElement
}
function edit(value: string, label?: string) {
  fireEvent.change(field(label), { target: { value } })
}
function copies() {
  return readDrafts<string>(window.localStorage, { scope, record }).map((entry) => entry.value)
}
function seed(revision: number, value: string) {
  writeDraft(
    window.localStorage,
    { scope, record },
    {
      id: 'previous-visit',
      revision: String(revision),
      updatedAt: Date.now(),
      value,
    }
  )
}

beforeEach(() => {
  record = 'recipe-' + ++nextRecord
  window.localStorage.clear()
  window.sessionStorage.clear()
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
})

describe('authoring draft recovery', () => {
  it('writes only edits and restores them after leaving and reopening the editor', async () => {
    const view = render(editor())
    expect(copies()).toEqual([])
    edit('Weekend rye')
    await waitFor(() => expect(copies()).toContain('Weekend rye'))
    view.unmount()
    render(editor())
    await waitFor(() => expect(field().value).toBe('Weekend rye'))
  })

  it('waits for the authoritative revision before restoring the matching draft', async () => {
    seed(8, 'My edits')
    const view = render(editor({ revision: 0, enabled: false }))
    expect(field().value).toBe(saved)
    view.rerender(editor({ revision: 8 }))
    await waitFor(() => expect(field().value).toBe('My edits'))
  })

  it('does not expose saved drafts to an unauthenticated session', () => {
    seed(1, 'Saved for the owner')
    render(editor({}, false))
    expect(field().value).toBe(saved)
    expect(screen.queryByRole('button', { name: /restore draft/i })).toBeNull()
  })

  it('keeps an older revision separate until the user chooses to restore it', async () => {
    seed(1, 'An earlier draft')
    render(editor({ revision: 2 }))
    expect(field().value).toBe(saved)
    expect(copies()).toEqual(['An earlier draft'])
    fireEvent.click(await screen.findByRole('button', { name: /restore draft/i }))
    await waitFor(() => expect(field().value).toBe('An earlier draft'))
  })

  it('clears a successful save without rewriting it when the component renders again', async () => {
    const view = render(editor())
    edit('Saved update')
    await waitFor(() => expect(copies()).toContain('Saved update'))
    fireEvent.click(screen.getByRole('button', { name: 'Finish Name' }))
    view.rerender(editor())
    expect(copies()).toEqual([])
    edit('Another update')
    await waitFor(() => expect(copies()).toEqual(['Another update']))
  })

  it('explicitly discards the local copy and returns the fields to their saved values', async () => {
    render(editor())
    edit('Throw this away')
    await waitFor(() => expect(copies()).toContain('Throw this away'))
    fireEvent.click(screen.getByRole('button', { name: /discard draft/i }))
    await waitFor(() => expect(field().value).toBe(saved))
    expect(copies()).toEqual([])
  })

  it('keeps concurrent edits independent and clears only the saved editor', async () => {
    render(editor({ label: 'First tab' }))
    render(editor({ label: 'Second tab' }))
    edit('First edit', 'First tab')
    edit('Second edit', 'Second tab')
    await waitFor(() => expect(copies().sort()).toEqual(['First edit', 'Second edit']))
    fireEvent.click(screen.getByRole('button', { name: 'Finish First tab' }))
    expect(copies()).toEqual(['Second edit'])
    expect(field('Second tab').value).toBe('Second edit')
  })

  it('does not resurrect edits after the user returns to the saved values', () => {
    const view = render(editor())
    edit('Changed')
    expect(copies()).toEqual(['Changed'])
    edit(saved)
    expect(copies()).toEqual([])
    view.unmount()
    render(editor())
    expect(field().value).toBe(saved)
  })

  it('preserves an existing writer when a copied tab opens after the first edit', async () => {
    const first = render(editor({ label: 'First tab' }))
    edit('Original draft', 'First tab')
    const second = render(editor({ label: 'Second tab' }))
    expect(field('Second tab').value).toBe('Original draft')
    edit('Independent second draft', 'Second tab')
    expect(copies().sort()).toEqual(['Independent second draft', 'Original draft'])
    second.unmount()
    // The first document still owns its original draft after the second tab leaves.
    edit('First draft continued', 'First tab')
    expect(copies().sort()).toEqual(['First draft continued', 'Independent second draft'])
    first.unmount()
    render(editor({ label: 'Reopened first tab' }))
    expect(field('Reopened first tab').value).toBe('First draft continued')
  })

  it('releases ownership on pagehide so reopening and saving leaves no abandoned predecessor', () => {
    render(editor({ label: 'Closing tab' }))
    edit('Brew day', 'Closing tab')
    // Native close/reload sends pagehide without requiring React to unmount.
    window.dispatchEvent(new Event('pagehide'))
    render(editor({ label: 'Reopened tab' }))
    expect(field('Reopened tab').value).toBe('Brew day')
    expect(copies()).toEqual(['Brew day'])
    fireEvent.click(screen.getByRole('button', { name: 'Finish Reopened tab' }))
    expect(copies()).toEqual([])
  })

  it('preserves intervening input when an editor becomes enabled after loading', () => {
    seed(1, 'A previous visit')
    const view = render(editor({ enabled: false }))
    edit('Typed before load finished')
    view.rerender(editor())
    expect(field().value).toBe('Typed before load finished')
    expect(copies().sort()).toEqual(['A previous visit', 'Typed before load finished'])
    expect(screen.getByRole('button', { name: 'Restore draft' })).toBeTruthy()
  })

  it('discards the latest of several edits, with no remaining older snapshot', () => {
    render(editor())
    edit('First edit')
    edit('Second edit')
    fireEvent.click(screen.getByRole('button', { name: 'Discard draft' }))
    expect(copies()).toEqual([])
    expect(field().value).toBe(saved)
  })

  it('keeps the prior safe snapshot while sensitive input is paused and retires it on explicit save', () => {
    render(editor())
    edit('Safe notes')
    edit('Authorization: Bearer example-test-value')
    expect(copies()).toEqual(['Safe notes'])
    expect(screen.getByRole('status').textContent).toContain('paused')
    expect(screen.queryByText('Draft saved on this browser.')).toBeNull()
    expect(field().value).toContain('Bearer')
    fireEvent.click(screen.getByRole('button', { name: 'Finish Name' }))
    expect(copies()).toEqual([])
  })

  it('reports tab-only recovery and keeps the draft when browser storage is full', () => {
    const view = render(editor())
    const normal = Storage.prototype.setItem
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(function (this: Storage, key, value) {
      if (this === window.localStorage) throw new DOMException('Quota', 'QuotaExceededError')
      normal.call(this, key, value)
    })
    edit('Tab-only notes')
    expect(screen.getByRole('status').textContent).toContain(
      'only in this tab'.replace('only ', '')
    )
    expect(copies()).toEqual([])
    view.unmount()
    render(editor())
    expect(field().value).toBe('Tab-only notes')
  })

  it('exposes a storage failure, retains the input, and retries the same edits', async () => {
    render(editor())
    const blocked = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('Storage is full', 'QuotaExceededError')
    })
    edit('Keep this text')
    const retry = await screen.findByRole('button', { name: 'Retry draft storage' })
    expect(field().value).toBe('Keep this text')
    expect(copies()).toEqual([])
    blocked.mockRestore()
    fireEvent.click(retry)
    await waitFor(() => expect(copies()).toContain('Keep this text'))
  })
})
