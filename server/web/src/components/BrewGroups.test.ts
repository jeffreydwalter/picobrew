// @vitest-environment jsdom
import { createElement } from 'react'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { BrewGroupManager, BrewInvitations } from './BrewGroups'
import { HubContext, type HubState } from '../context'
import type { Device } from '../types'

const originalShowModal = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'showModal')
beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {
    configurable: true,
    value: function (this: HTMLDialogElement) {
      this.setAttribute('open', '')
    },
  })
})
afterEach(() => {
  cleanup()
  if (originalShowModal)
    Object.defineProperty(HTMLDialogElement.prototype, 'showModal', originalShowModal)
  else Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal')
  vi.unstubAllGlobals()
})
function brewer(id: string, model: string) {
  return { id, name: id, model, adapter: 'pico-standalone', online: true } as Device
}
const devices = [
  brewer('Pico S', 'pico-s'),
  brewer('Z1', 'z-series'),
  brewer('Z2', 'z-series'),
  brewer('Fermentation monitor', 'picoferm'),
]
function mount(child: ReturnType<typeof createElement>) {
  const hub = {
    notify: vi.fn(),
    session: { authenticated: true, demo: false },
  } as unknown as HubState
  return render(createElement(HubContext.Provider, { value: hub }, child))
}

it('groups only explicitly selected brewers and accepts a stock Zymatic menu member', async () => {
  const fetcher = vi.fn(async (_url: RequestInfo | URL, init?: RequestInit) =>
    Response.json(
      init?.method === 'POST'
        ? {}
        : {
            groups: [],
            stock_candidates: [{ id: 'stock-zymatic:ABC', name: 'Zymatic ABC' }],
          }
    )
  )
  vi.stubGlobal('fetch', fetcher)
  mount(createElement(BrewGroupManager, { devices }))
  fireEvent.click(await screen.findByRole('button', { name: 'Group machines' }))
  fireEvent.change(screen.getByLabelText('Group name'), { target: { value: 'Brew day' } })
  expect(screen.queryByRole('checkbox', { name: /fermentation/i })).toBeNull()
  fireEvent.click(screen.getByRole('checkbox', { name: 'Pico S' }))
  expect((screen.getByRole('button', { name: 'Group' }) as HTMLButtonElement).disabled).toBe(true)
  fireEvent.click(await screen.findByRole('checkbox', { name: /Zymatic ABC/ }))
  fireEvent.click(screen.getByRole('button', { name: 'Group' }))
  await waitFor(() => expect(fetcher.mock.calls.some(([, v]) => v?.method === 'POST')).toBe(true))
  const submit = fetcher.mock.calls.find(([, v]) => v?.method === 'POST')![1]!
  expect(JSON.parse(String(submit.body))).toMatchObject({
    name: 'Brew day',
    device_ids: ['Pico S', 'stock-zymatic:ABC'],
  })
})

it('recovers a group on return and clears its draft only after an explicit save', async () => {
  const fetcher = vi.fn(async (_url: RequestInfo | URL, _init?: RequestInit) =>
    Response.json({ groups: [], stock_candidates: [] })
  )
  vi.stubGlobal('fetch', fetcher)
  const view = mount(createElement(BrewGroupManager, { devices }))
  fireEvent.click(await screen.findByRole('button', { name: 'Group machines' }))
  fireEvent.change(screen.getByLabelText('Group name'), { target: { value: 'Weekend brewers' } })
  fireEvent.click(screen.getByRole('checkbox', { name: 'Z1' }))
  fireEvent.click(screen.getByRole('checkbox', { name: 'Z2' }))
  view.unmount()

  mount(createElement(BrewGroupManager, { devices }))
  fireEvent.click(await screen.findByRole('button', { name: 'Group machines' }))
  expect(await screen.findByDisplayValue('Weekend brewers')).toBeTruthy()
  for (const name of ['Z1', 'Z2']) {
    expect(screen.getByRole<HTMLInputElement>('checkbox', { name }).checked).toBe(true)
  }
  const writes = () =>
    fetcher.mock.calls.filter(([, init]) => init?.method && init.method !== 'GET')
  expect(writes()).toHaveLength(0)
  fireEvent.click(screen.getByRole('button', { name: 'Group' }))
  await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull())
  expect(writes()).toHaveLength(1)
  expect(JSON.parse(String(writes()[0][1]?.body))).toEqual({
    name: 'Weekend brewers',
    device_ids: ['Z1', 'Z2'],
    revision: 0,
  })

  fireEvent.click(screen.getByRole('button', { name: 'Group machines' }))
  expect(screen.getByLabelText<HTMLInputElement>('Group name').value).toBe('')
  expect(screen.getByRole<HTMLInputElement>('checkbox', { name: 'Z1' }).checked).toBe(false)
})

it('stages a stock Zymatic invitation only after an explicit click', async () => {
  const invite = {
    id: 'a123',
    source_name: 'Z1',
    group_name: 'Brew day',
    target_device_id: 'stock-zymatic:ABC',
    menu_serial: 'ABC',
    recipe_name: 'Amber',
    state: 'pending',
    action: 'brew',
    expires_at: new Date(Date.now() + 100000).toISOString(),
  }
  const fetcher = vi.fn(async (_url: RequestInfo | URL, _init?: RequestInit) =>
    Response.json({ invites: [invite] })
  )
  vi.stubGlobal('fetch', fetcher)
  mount(createElement(BrewInvitations, { devices }))
  const accept = await screen.findByRole('button', { name: 'Add to brewer menu' })
  expect(fetcher.mock.calls.every(([, v]) => v?.method !== 'POST')).toBe(true)
  fireEvent.click(accept)
  await waitFor(() =>
    expect(
      fetcher.mock.calls.some(
        ([url, v]) =>
          String(url).endsWith('/stock-zymatic:ABC/brew-invite/a123/respond') &&
          v?.body === '{"accept":true}'
      )
    ).toBe(true)
  )
})

it('shows the source coffee settings before opening the receiving Z’s program review', async () => {
  const invite = {
    id: 'a123',
    action: 'z_program',
    program_id: 22,
    program_name: 'Hot coffee',
    group_name: 'Z stack',
    source_name: 'Z1',
    target_device_id: 'Z2',
    state: 'pending',
    temperature_f: 176,
    water_l: 3.78541,
    intensity: 9,
    time_seconds: 1200,
    expires_at: new Date(Date.now() + 100000).toISOString(),
  }
  const fetcher = vi.fn(async (_url: RequestInfo | URL, init?: RequestInit) =>
    Response.json(
      init?.method === 'POST' ? { ...invite, state: 'accepted' } : { invites: [invite] }
    )
  )
  vi.stubGlobal('fetch', fetcher)
  mount(createElement(BrewInvitations, { devices }))
  expect(await screen.findByText('Hot coffee · Z stack')).toBeTruthy()
  expect(screen.getByText('3.79 L · 176.0°F · 20 min · Intensity 9/15')).toBeTruthy()
  expect(fetcher.mock.calls.every(([, v]) => v?.method !== 'POST')).toBe(true)
  fireEvent.click(screen.getByRole('button', { name: 'Review on brewer' }))
  await waitFor(() =>
    expect(
      fetcher.mock.calls.some(
        ([url, v]) =>
          String(url).endsWith('/Z2/brew-invite/a123/respond') && v?.body === '{"accept":true}'
      )
    ).toBe(true)
  )
})

it('shows the dial labels while reviewing a stock Z group invitation', async () => {
  const invite = {
    id: 'brew-z2',
    action: 'brew',
    group_name: 'Brew day',
    source_name: 'Z1',
    target_device_id: 'stock-z:z2',
    stock_z_name: 'Z2',
    stock_z_url: 'http://192.168.20.36',
    recipe_name: 'Pale ale',
    state: 'pending',
    expires_at: new Date(Date.now() + 100000).toISOString(),
    stock_z_review: {
      label_changes: [
        { source: 'Summer garden pale ale', label: 'Summer garden pale' },
        { source: 'Single Step Infusion Mash', label: 'Mash', step: 1 },
      ],
    },
  }
  vi.stubGlobal(
    'fetch',
    vi.fn(async () => Response.json({ invites: [invite] }))
  )
  mount(createElement(BrewInvitations, { devices }))
  fireEvent.click(await screen.findByRole('button', { name: 'Review replacement' }))
  expect(
    screen.getByText('Recipe name · “Summer garden pale ale” appears as “Summer garden pale”')
  ).toBeTruthy()
  expect(screen.getByText('Step 1 · “Single Step Infusion Mash” appears as “Mash”')).toBeTruthy()
  const replace = screen.getByRole('button', {
    name: 'Replace working recipe',
  }) as HTMLButtonElement
  expect(replace.disabled).toBe(true)
})
