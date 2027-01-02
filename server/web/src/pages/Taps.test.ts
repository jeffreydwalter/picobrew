// @vitest-environment jsdom
import { createElement } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import type { Brew, Keg, TapList } from '../types'
import { HubContext, type HubState } from '../context'
import { KegDialog } from '../components/KegDialog'
import { canFillKeg } from '../lib/taps'
import TapBoard from './TapBoard'
import Taps from './Taps'

const keg = (change: Partial<Keg>): Keg => ({
  id: 'porter',
  name: 'Porter',
  brewery: '',
  style: '',
  description: '',
  abv: null,
  ibu: null,
  label: '',
  state: 'ready',
  liters: null,
  filled_on: '',
  notes: '',
  tapped_at: null,
  finished_at: null,
  created_at: '2026-01-01T00:00:00Z',
  revision: 1,
  ...change,
})
const list: TapList = {
  name: 'Garage',
  taps: 2,
  guest_board: true,
  revision: 1,
  kegs: [
    keg({ state: 'tapped', tap: 1, revision: 2 }),
    keg({ id: 'pale', name: 'Pale', description: 'Citrus', notes: 'Private', revision: 4 }),
    keg({ id: 'young', name: 'Young', state: 'conditioning' }),
  ],
}
const hub = {
  session: { authenticated: true, demo: false },
  brews: [],
  recipes: [],
  notify: vi.fn(),
} as unknown as HubState
const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status })
const fetchMock = vi.fn()
beforeEach(() => {
  window.localStorage.clear()
  window.sessionStorage.clear()
  vi.stubGlobal('fetch', fetchMock)
  HTMLDialogElement.prototype.showModal = function () {
    this.open = true
  }
})
afterEach(() => {
  cleanup()
  vi.useRealTimers()
  vi.unstubAllGlobals()
  fetchMock.mockReset()
})
const advance = (ms: number) => act(async () => void (await vi.advanceTimersByTimeAsync(ms)))
const open = () => render(createElement(HubContext.Provider, { value: hub }, createElement(Taps)))
async function chooseAction(name: string) {
  fireEvent.click(await screen.findByRole('button', { name: 'Actions' }))
  fireEvent.click(screen.getByRole('menuitem', { name }))
}

it.each([false, true])('respects guest board sharing (%s) in the header', async (shared) => {
  fetchMock.mockImplementation(async () => reply({ ...list, guest_board: shared }))
  open()
  fireEvent.click(await screen.findByRole('button', { name: 'Actions' }))
  expect(screen.getByRole('menuitem', { name: 'Tap settings' })).toBeTruthy()
  expect(screen.getByRole('menuitem', { name: 'Change board look' }).getAttribute('href')).toBe(
    '#/taps/design'
  )
  const link = screen.queryByRole('menuitem', { name: 'Guest board' })
  if (shared) {
    expect(link?.getAttribute('href')).toBe('#/board')
    expect(link?.getAttribute('target')).toBe('_blank')
  } else expect(link).toBeNull()
})

it('offers Add a keg directly before taps are set up', async () => {
  fetchMock.mockImplementation(async () => reply({ ...list, taps: 0, guest_board: false }))
  open()
  fireEvent.click(await screen.findByRole('button', { name: 'Add a keg' }))
  expect(screen.getByRole('dialog')).toBeTruthy()
})

it('sends the kegs that were reviewed when changing a tap', async () => {
  fetchMock.mockImplementation(async () => reply(list))
  open()
  const tap = await screen.findByRole('listitem', { name: 'Tap 1' })
  fireEvent.click(within(tap).getByRole('button', { name: 'Change keg' }))
  const dialog = screen.getByRole('dialog', { name: 'Change the keg on tap 1' })
  const next = within(dialog).getByLabelText('Next keg')
  expect(within(next).queryByRole('option', { name: 'Young' })).toBeNull()
  fireEvent.change(next, { target: { value: 'pale' } })
  expect(within(dialog).getByText('Citrus')).toBeTruthy()
  expect(within(dialog).queryByText('Private')).toBeNull()
  fireEvent.click(within(dialog).getByRole('button', { name: 'Put on tap' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  const [path, request] = fetchMock.mock.calls.find(([, init]) => init.method === 'PUT')!
  expect(path).toBe('/api/v1/taps/1')
  expect(JSON.parse(request.body)).toEqual({
    keg_id: 'pale',
    keg_revision: 4,
    current_keg_id: 'porter',
    current_keg: 'finished',
    current_keg_revision: 2,
  })
})

it('keeps both reviewed keg revisions when the list refreshes', async () => {
  vi.useFakeTimers()
  fetchMock.mockImplementation(async () => reply(list))
  open()
  await advance(0)
  const tap = screen.getByRole('listitem', { name: 'Tap 1' })
  fireEvent.click(within(tap).getByRole('button', { name: 'Change keg' }))
  fireEvent.change(screen.getByLabelText('Next keg'), { target: { value: 'pale' } })
  const moved = keg({ id: 'pale', name: 'Pale', state: 'tapped', tap: 2, revision: 5 })
  fetchMock.mockImplementation(async (_, init) =>
    init?.method === 'PUT'
      ? reply({ error: { code: 'conflict', message: 'This record changed' } }, 409)
      : reply({ ...list, kegs: [{ ...list.kegs[0], revision: 7 }, moved] })
  )
  await advance(30000)
  fireEvent.click(screen.getByRole('button', { name: 'Put on tap' }))
  await advance(0)
  const [, request] = fetchMock.mock.calls.find(([, init]) => init.method === 'PUT')!
  expect(JSON.parse(request.body)).toMatchObject({
    keg_id: 'pale',
    keg_revision: 4,
    current_keg_revision: 2,
  })
  expect(screen.queryByRole('dialog')).toBeNull()
  expect(hub.notify).toHaveBeenCalledWith('This record changed', 'error')
})

it('refreshes a re-tapped keg after a stale finish and waits for the owner to try again', async () => {
  fetchMock.mockImplementation(async () => reply(list))
  open()
  fireEvent.click(await screen.findByRole('button', { name: 'Change keg' }))
  const reTapped = { ...list.kegs[0], name: 'Re-tapped Porter', revision: 4 }
  const refreshed = { ...list, kegs: [reTapped] }
  fetchMock.mockImplementation(async (_, init) =>
    init?.method === 'PUT'
      ? reply({ error: { code: 'conflict', message: 'This record changed' } }, 409)
      : reply(refreshed)
  )
  fireEvent.click(screen.getByRole('button', { name: 'Take off tap' }))
  await screen.findByRole('heading', { name: reTapped.name })
  expect(screen.queryByRole('dialog')).toBeNull()
  const changes = () =>
    fetchMock.mock.calls
      .filter(([, init]) => init.method === 'PUT')
      .map(([, init]) => JSON.parse(init.body))
  expect(changes()).toEqual([
    {
      keg_id: '',
      keg_revision: 0,
      current_keg_id: reTapped.id,
      current_keg_revision: 2,
      current_keg: 'finished',
    },
  ])
  fireEvent.click(screen.getByRole('button', { name: 'Change keg' }))
  expect(screen.getByLabelText('Current keg: Re-tapped Porter')).toBeTruthy()
  fetchMock.mockImplementation(async () => reply({ ...list, kegs: [] }))
  fireEvent.click(screen.getByRole('button', { name: 'Take off tap' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(changes()).toHaveLength(2)
  expect(changes()[1]).toMatchObject({ current_keg_revision: 4, current_keg: 'finished' })
})

it.each([
  ['Edit Pale', 'Save keg', 'Beer', 'New Pale'],
  ['Tap settings', 'Save', 'Name on the guest board', 'New name'],
])('reviews and retains a draft after a conflict in %s', async (button, save, field, value) => {
  fetchMock.mockImplementation(async () => reply(list))
  open()
  if (button === 'Tap settings') await chooseAction(button)
  else fireEvent.click(await screen.findByRole('button', { name: button }))
  fireEvent.change(screen.getByLabelText(field), { target: { value: 'My edit' } })
  const [porter, pale] = list.kegs
  const newer = { ...pale, name: 'New Pale', revision: 5 }
  const changed = { ...list, revision: list.revision + 1, name: 'New name', kegs: [porter, newer] }
  fetchMock.mockImplementation(async (_, init) =>
    init?.method === 'PUT'
      ? reply({ error: { code: 'conflict', message: 'This record changed' } }, 409)
      : reply(changed)
  )
  fireEvent.click(screen.getByRole('button', { name: save }))
  if (field === 'Beer') await screen.findByText(/changed while you were editing/)
  else {
    const restore = await screen.findByRole('button', { name: /restore draft/i })
    expect(screen.getByLabelText(field)).toHaveProperty('value', value)
    fireEvent.click(restore)
  }
  expect(screen.getByLabelText(field)).toHaveProperty('value', 'My edit')
  await screen.findByRole('heading', { name: 'New Pale' })
  fireEvent.click(screen.getByRole('button', { name: 'Close' }))
  if (button === 'Tap settings') await chooseAction(button)
  else fireEvent.click(screen.getByRole('button', { name: button.replace('Pale', 'New Pale') }))
  await waitFor(() => expect(screen.getByLabelText(field)).toHaveProperty('value', 'My edit'))
  fireEvent.click(screen.getByRole('button', { name: /discard draft/i }))
  expect(screen.getByLabelText(field)).toHaveProperty('value', value)
})

it.each([
  ['Edit Pale', 'Save keg'],
  ['Change keg', 'Put on tap'],
])('drops a keg removed elsewhere after %s', async (button, save) => {
  fetchMock.mockImplementation(async () => reply(list))
  open()
  fireEvent.click(await screen.findByRole('button', { name: button }))
  const next = screen.queryByLabelText('Next keg')
  if (next) fireEvent.change(next, { target: { value: 'pale' } })
  fetchMock.mockImplementation(async (_, init) =>
    init?.method === 'PUT'
      ? reply({ error: { code: 'not_found', message: 'Record not found' } }, 404)
      : reply({ ...list, kegs: [list.kegs[0]] })
  )
  fireEvent.click(screen.getByRole('button', { name: save }))
  await waitFor(() => expect(screen.queryByRole('heading', { name: 'Pale' })).toBeNull())
})

it('keeps the form open when a keg from a brew page is rejected', async () => {
  const onSaved = vi.fn()
  const brew = { id: 'brew', recipe_name: 'Porter' } as Brew
  fetchMock.mockImplementation(async () =>
    reply({ error: { code: 'keg_exists', message: 'This keg was already added' } }, 409)
  )
  const dialog = createElement(KegDialog, { brew, onClose: vi.fn(), onSaved })
  render(createElement(HubContext.Provider, { value: hub }, dialog))
  fireEvent.change(screen.getByLabelText('Beer'), { target: { value: 'My porter' } })
  fireEvent.click(screen.getByRole('button', { name: 'Save keg' }))
  await screen.findByText('This keg was already added')
  expect(screen.getByLabelText('Beer')).toHaveProperty('value', 'My porter')
  expect(onSaved).not.toHaveBeenCalled()
})

it('keeps unknown measurements empty when saving a keg', async () => {
  fetchMock.mockImplementation(async () => reply(list))
  open()
  await chooseAction('Add a keg')
  fireEvent.change(screen.getByLabelText('Beer'), { target: { value: 'Saison' } })
  fireEvent.click(screen.getByRole('button', { name: 'Save keg' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  const [, request] = fetchMock.mock.calls.find(([, init]) => init.method === 'POST')!
  expect(JSON.parse(request.body)).toMatchObject({
    name: 'Saison',
    state: 'conditioning',
    abv: null,
    ibu: null,
    liters: null,
    filled_on: '',
  })
})

it('keeps the last guest list during a drop and clears it when turned off', async () => {
  vi.useFakeTimers()
  const board = {
    name: 'Garage',
    demo: false,
    taps: [
      { tap: 1, beer: keg({}), tapped_at: null },
      { tap: 2, beer: null, tapped_at: null },
    ],
  }
  fetchMock.mockImplementation(async () => reply(board))
  render(createElement(TapBoard))
  await advance(0)
  expect(screen.getByRole('heading', { name: 'Porter' })).toBeTruthy()
  expect(screen.getByRole('heading', { name: 'Empty' })).toBeTruthy()
  fetchMock.mockRejectedValue(new TypeError('Failed to fetch'))
  await advance(30000)
  expect(screen.getByRole('heading', { name: 'Porter' })).toBeTruthy()
  expect(screen.getByText(/may be out of date/)).toBeTruthy()
  fetchMock.mockImplementation(async () =>
    reply({ error: { code: 'guest_board_off', message: 'The guest board is off' } }, 404)
  )
  await advance(30000)
  expect(screen.queryByRole('heading', { name: 'Porter' })).toBeNull()
  expect(screen.getByText('The guest board is off')).toBeTruthy()
})

it.each([
  [{ command: 'brew', model: 'z-series', state: 'completed' }, true],
  [{ command: 'manual', model: 'zymatic', state: 'ended' }, true],
  [{ command: 'brew', model: 'z-series', state: 'recording' }, false],
  [{ command: 'rinse', model: 'z-series', state: 'completed' }, false],
  [{ command: 'brew', model: 'picoferm', state: 'completed' }, false],
])('offers a keg only for a finished brew: %o', (brew, expected) => {
  expect(canFillKeg(brew as Brew)).toBe(expected)
})

it('follows a different brew until the name is typed', async () => {
  const brews = [
    { id: 'a', recipe_id: 'porter', recipe_revision: 1, recipe_name: 'Studio Porter' },
    { id: 'b', recipe_id: 'pale', recipe_revision: 1, recipe_name: 'Weekend Pale' },
  ].map((brew) => ({ ...brew, command: 'brew', model: 'z-series', state: 'completed' }))
  const recipes = [
    { id: 'porter', revision: 1, style: 'Robust Porter' },
    { id: 'pale', revision: 1, style: 'American Pale Ale' },
  ]
  fetchMock.mockImplementation(async () => reply(list))
  const value = { ...hub, brews, recipes } as unknown as HubState
  render(createElement(HubContext.Provider, { value }, createElement(Taps)))
  await chooseAction('Add a keg')
  const field = (name: string) => screen.getByLabelText(name) as HTMLInputElement
  const choose = (id: string) => fireEvent.change(field('Brew'), { target: { value: id } })
  choose('a')
  choose('b')
  expect([field('Beer').value, field('Style').value]).toEqual(['Weekend Pale', 'American Pale Ale'])
  fireEvent.change(field('Beer'), { target: { value: 'Pale for Friday' } })
  choose('a')
  expect([field('Beer').value, field('Style').value]).toEqual(['Pale for Friday', 'Robust Porter'])
})

it.each([
  { revision: 1, expected: 'Brewed style' },
  { revision: 2, expected: '' },
  { revision: undefined, expected: '' },
])(
  'fills a journal keg from the recorded recipe revision ($revision)',
  async ({ revision, expected }) => {
    const brew = {
      id: 'brew',
      recipe_id: 'porter',
      recipe_revision: revision,
      recipe_name: 'Porter',
    } as Brew
    const recipes = [{ id: 'porter', revision: 3, style: 'Current library style' }]
    const value = { ...hub, recipes } as HubState
    fetchMock.mockImplementation(async (path) =>
      path === '/api/v1/recipes/porter/revisions'
        ? reply([...recipes, { id: 'porter', revision: 1, style: 'Brewed style' }])
        : reply({})
    )
    render(
      createElement(
        HubContext.Provider,
        { value },
        createElement(KegDialog, { brew, onClose: vi.fn(), onSaved: vi.fn() })
      )
    )
    const save = screen.getByRole('button', { name: 'Save keg' })
    await waitFor(() => expect(save).toHaveProperty('disabled', false))
    expect(screen.getByLabelText('Style')).toHaveProperty('value', expected)
    fireEvent.click(save)
    await waitFor(() =>
      expect(fetchMock.mock.calls.some(([path]) => path === '/api/v1/kegs')).toBe(true)
    )
    const [, request] = fetchMock.mock.calls.find(([path]) => path === '/api/v1/kegs')!
    expect(JSON.parse(request.body)).toMatchObject({ brew_id: 'brew', style: expected })
  }
)

it('keeps the selected brew and typed style when an earlier archive read finishes', async () => {
  const brews = ['first', 'second'].map((id) => ({
    id,
    recipe_id: id,
    recipe_revision: 1,
    recipe_name: id,
    command: 'brew',
    state: 'completed',
    model: 'z-series',
  }))
  const value = { ...hub, brews } as unknown as HubState
  let earlier!: (response: Response) => void
  let later!: (response: Response) => void
  fetchMock.mockImplementation(async (path) => {
    if (path.includes('/recipes/first/'))
      return new Promise<Response>((resolve) => {
        earlier = resolve
      })
    if (path.includes('/recipes/second/'))
      return new Promise<Response>((resolve) => {
        later = resolve
      })
    return reply(list)
  })
  render(createElement(HubContext.Provider, { value }, createElement(Taps)))
  await chooseAction('Add a keg')
  const chooser = screen.getByLabelText('Brew')
  const style = screen.getByLabelText('Style')
  fireEvent.change(chooser, { target: { value: 'first' } })
  fireEvent.change(chooser, { target: { value: 'second' } })
  await act(async () => earlier(reply([{ id: 'first', revision: 1, style: 'Old choice' }])))
  expect(style).toHaveProperty('value', '')
  fireEvent.change(style, { target: { value: 'Owner style' } })
  await act(async () => later(reply([{ id: 'second', revision: 1, style: 'Recorded style' }])))
  expect(style).toHaveProperty('value', 'Owner style')
  expect(chooser).toHaveProperty('value', 'second')
})

it('retries the exact cleared style after a journal response is lost and the archive arrives', async () => {
  const brew = {
    id: 'brew',
    recipe_id: 'porter',
    recipe_revision: 1,
    recipe_name: 'Porter',
  } as Brew
  const dialog = () =>
    render(
      createElement(
        HubContext.Provider,
        { value: hub },
        createElement(KegDialog, { brew, onClose: vi.fn(), onSaved: vi.fn() })
      )
    )
  let load!: (response: Response) => void
  fetchMock.mockImplementation(async (path) => {
    if (path.endsWith('/revisions'))
      return new Promise<Response>((resolve) => {
        load = resolve
      })
    throw new TypeError('Lost response')
  })
  const first = dialog()
  const style = screen.getByLabelText('Style')
  fireEvent.change(style, { target: { value: 'Temporary' } })
  fireEvent.change(style, { target: { value: '' } })
  fireEvent.click(screen.getByRole('button', { name: 'Save keg' }))
  await screen.findByText('Lost response')
  first.unmount()
  dialog()
  await screen.findByRole('button', { name: /discard draft/i })
  await act(async () => load(reply([{ id: 'porter', revision: 1, style: 'Archived style' }])))
  expect(screen.getByLabelText('Style')).toHaveProperty('value', '')
  fetchMock.mockResolvedValueOnce(reply({}))
  fireEvent.click(screen.getByRole('button', { name: 'Save keg' }))
  const writes = fetchMock.mock.calls
    .filter(([path]) => path === '/api/v1/kegs')
    .map(([, request]) => JSON.parse(request.body))
  expect(writes).toHaveLength(2)
  expect(writes[0]).toMatchObject({ brew_id: 'brew', style: '' })
  expect(writes[1]).toEqual(writes[0])
})

it('keeps both sets of changes when a keg was saved elsewhere', async () => {
  fetchMock.mockImplementation(async () => reply(list))
  open()
  fireEvent.click(await screen.findByRole('button', { name: 'Edit Pale' }))
  fireEvent.change(screen.getByLabelText('Beer'), { target: { value: 'My edit' } })
  fireEvent.change(screen.getByLabelText('Style'), { target: { value: 'Pale ale' } })
  const moved = keg({
    id: 'pale',
    name: 'Pale',
    style: 'IPA',
    brewery: 'Brew studio',
    state: 'tapped',
    tap: 2,
    revision: 5,
  })
  let conflict = true
  fetchMock.mockImplementation(async (_, init) => {
    if (init?.method !== 'PUT') return reply({ ...list, kegs: [list.kegs[0], moved] })
    if (!conflict) return reply(moved)
    conflict = false
    return reply({ error: { code: 'conflict', message: 'This record changed' } }, 409)
  })
  fireEvent.click(screen.getByRole('button', { name: 'Save keg' }))
  await screen.findByText(
    /changed while you were editing.*now on tap.*Saving replaces Style \(now IPA\)\./
  )
  expect(screen.getByLabelText('Brewery')).toHaveProperty('value', 'Brew studio')
  fireEvent.click(screen.getByRole('button', { name: 'Save keg' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  const saves = fetchMock.mock.calls.filter(([, init]) => init.method === 'PUT')
  expect(JSON.parse(saves[1][1].body)).toMatchObject({
    name: 'My edit',
    style: 'Pale ale',
    brewery: 'Brew studio',
    state: 'tapped',
    revision: 5,
  })
})

it('recovers the same keg and request ID after a lost reply and reopening', async () => {
  fetchMock.mockImplementation(async () => reply(list))
  open()
  await chooseAction('Add a keg')
  fireEvent.change(screen.getByLabelText('Beer'), { target: { value: 'Saison' } })
  fetchMock.mockRejectedValueOnce(new TypeError('Failed to fetch'))
  fireEvent.click(screen.getByRole('button', { name: 'Save keg' }))
  await waitFor(() =>
    expect(screen.getByRole('button', { name: 'Save keg' })).toHaveProperty('disabled', false)
  )
  fireEvent.click(screen.getByRole('button', { name: 'Close' }))
  await chooseAction('Add a keg')
  await waitFor(() => expect(screen.getByLabelText('Beer')).toHaveProperty('value', 'Saison'))
  fireEvent.click(screen.getByRole('button', { name: 'Save keg' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  const ids = fetchMock.mock.calls
    .filter(([, init]) => init.method === 'POST')
    .map(([, init]) => JSON.parse(init.body).id)
  expect(ids).toHaveLength(2)
  expect(ids[0]).toMatch(/^[0-9a-f]{32}$/)
  expect(ids[1]).toBe(ids[0])
  await chooseAction('Add a keg')
  expect(screen.getByLabelText('Beer')).toHaveProperty('value', '')
})

it.each([false, true])(
  'retries a journal fill after a lost response (brew renamed: %s)',
  async (renamed) => {
    const brew = { id: 'brew-a', recipe_name: 'Studio Porter' } as Brew
    const dialog = (source = brew) =>
      render(
        createElement(
          HubContext.Provider,
          { value: hub },
          createElement(KegDialog, { brew: source, onClose: vi.fn(), onSaved: vi.fn() })
        )
      )
    const first = dialog()
    fetchMock.mockRejectedValueOnce(new TypeError('Lost response'))
    fireEvent.click(screen.getByRole('button', { name: 'Save keg' }))
    await screen.findByText('Lost response')
    first.unmount()
    dialog(renamed ? { ...brew, recipe_name: 'Revised name' } : brew)
    if (renamed) {
      expect(screen.getByRole('button', { name: 'Save keg' })).toHaveProperty('disabled', true)
      fireEvent.click(await screen.findByRole('button', { name: /restore draft/i }))
    }
    await screen.findByRole('button', { name: /discard draft/i })
    expect(fetchMock).toHaveBeenCalledTimes(1)
    fetchMock.mockResolvedValueOnce(reply({}))
    fireEvent.click(screen.getByRole('button', { name: 'Save keg' }))
    await waitFor(() => expect(screen.queryByRole('button', { name: /discard draft/i })).toBeNull())
    const [firstRequest, retry] = fetchMock.mock.calls.map(([, request]) =>
      JSON.parse(request.body)
    )
    expect(firstRequest).toMatchObject({ brew_id: brew.id, name: brew.recipe_name })
    expect(retry).toEqual(firstRequest)
  }
)

it('reviews an earlier keg draft against its current tap and guest description before saving', async () => {
  const original = list.kegs[1]
  const changed = {
    ...original,
    revision: original.revision + 1,
    description: 'Peanut porter',
    state: 'tapped' as const,
    tap: 2,
  }
  const edit = (keg: Keg) =>
    render(
      createElement(
        HubContext.Provider,
        { value: hub },
        createElement(KegDialog, { keg, onClose: vi.fn(), onSaved: vi.fn() })
      )
    )
  const old = edit(original)
  fireEvent.change(screen.getByLabelText('Status'), { target: { value: 'finished' } })
  fireEvent.change(screen.getByLabelText('Private notes'), {
    target: { value: 'Sample on Friday' },
  })
  old.unmount()
  edit(changed)
  expect(screen.getByLabelText('Private notes')).toHaveProperty('value', original.notes)
  fireEvent.click(await screen.findByRole('button', { name: /restore draft/i }))
  expect(screen.getByLabelText('Private notes')).toHaveProperty('value', 'Sample on Friday')
  expect(screen.getByLabelText('Description for guests')).toHaveProperty('value', 'Peanut porter')
  expect(screen.queryByLabelText('Status')).toBeNull()
  expect(fetchMock).not.toHaveBeenCalled()
  fetchMock.mockResolvedValueOnce(reply(changed))
  fireEvent.click(screen.getByRole('button', { name: 'Save keg' }))
  expect(fetchMock).toHaveBeenCalledTimes(1)
  const [path, request] = fetchMock.mock.calls[0]
  expect(path).toBe('/api/v1/kegs/' + original.id)
  expect(JSON.parse(request.body)).toMatchObject({
    revision: changed.revision,
    description: changed.description,
    state: changed.state,
    notes: 'Sample on Friday',
  })
  await waitFor(() => expect(screen.queryByRole('button', { name: /discard draft/i })).toBeNull())
})
