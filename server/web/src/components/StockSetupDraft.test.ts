// @vitest-environment jsdom
import { createElement as h } from 'react'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { HubContext, type HubState } from '../context'
import { draftLanAddress } from '../lib/draftLanAddress'
import { StockBrewerSetup } from './StockBrewerFleet'
import { PicoFermAssociation } from './PicoFermAssociation'

const hub = {
  session: { authenticated: true, demo: false },
  devices: [{ id: 'brewer-one', adapter: 'pico-standalone', model: 'pico-pro', name: 'Kitchen' }],
  refresh: vi.fn(async () => {}),
  notify: vi.fn(),
} as unknown as HubState
const onClose = vi.fn()
const request = vi.fn<typeof fetch>()
const originalShowModal = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'showModal')
function setup() {
  return render(
    h(HubContext.Provider, { value: hub }, h(StockBrewerSetup, { onClose, onBack: onClose }))
  )
}
function association() {
  return render(h(HubContext.Provider, { value: hub }, h(PicoFermAssociation, { id: 'ferm' })))
}
beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  vi.clearAllMocks()
  request.mockReset()
  vi.stubGlobal('fetch', request)
  Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {
    configurable: true,
    value(this: HTMLDialogElement) {
      this.open = true
    },
  })
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
  if (originalShowModal)
    Object.defineProperty(HTMLDialogElement.prototype, 'showModal', originalShowModal)
  else Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal')
})
it('restores a stock registration on return and enrolls only on explicit submit', async () => {
  request.mockImplementation(async () => Response.json({}))
  const view = setup()
  fireEvent.change(screen.getByLabelText('Model on the brewer'), { target: { value: 'z-series' } })
  fireEvent.change(screen.getByLabelText('Machine name'), { target: { value: 'Garage Z' } })
  fireEvent.change(screen.getByLabelText('Program Maker address'), {
    target: { value: 'http://user:private-key@192.168.1.31/?token=hidden' },
  })
  view.unmount()
  expect(JSON.stringify(localStorage)).not.toMatch(/private-key|hidden/)
  const restored = setup()
  await waitFor(() =>
    expect(screen.getByLabelText<HTMLInputElement>('Machine name').value).toBe('Garage Z')
  )
  expect(screen.getByLabelText<HTMLInputElement>('Program Maker address').value).toBe('')
  fireEvent.change(screen.getByLabelText('Program Maker address'), {
    target: { value: 'http://192.168.1.31' },
  })
  restored.unmount()
  const reopened = setup()
  await waitFor(() =>
    expect(screen.getByLabelText<HTMLInputElement>('Program Maker address').value).toBe(
      'http://192.168.1.31'
    )
  )
  expect(request).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: 'Add stock brewer' }))
  await waitFor(() => expect(onClose).toHaveBeenCalledOnce())
  expect(request).toHaveBeenCalledOnce()
  expect(JSON.parse(String(request.mock.calls[0][1]?.body))).toEqual({
    name: 'Garage Z',
    base_url: 'http://192.168.1.31',
  })
  reopened.unmount()
  setup()
  expect(screen.getByLabelText<HTMLInputElement>('Machine name').value).toBe('')
})
it('recovers a PicoFerm association without updating the Hub until Save link', async () => {
  let current = { brewer_id: '', revision: 1 }
  request.mockImplementation(async (_url, options) => {
    if (options?.method === 'PUT') {
      const body = JSON.parse(String(options.body))
      expect(body).toEqual({ brewer_id: 'brewer-one', revision: 1 })
      current = { brewer_id: body.brewer_id, revision: 2 }
    }
    return Response.json(current)
  })
  const first = association()
  const select = screen.getByLabelText<HTMLSelectElement>('Brewer for this PicoFerm')
  await waitFor(() => expect(select.disabled).toBe(false))
  fireEvent.change(select, { target: { value: 'brewer-one' } })
  first.unmount()
  association()
  await waitFor(() =>
    expect(screen.getByLabelText<HTMLSelectElement>('Brewer for this PicoFerm').value).toBe(
      'brewer-one'
    )
  )
  expect(current.brewer_id).toBe('')
  fireEvent.click(screen.getByRole('button', { name: 'Save link' }))
  await waitFor(() => expect(hub.notify).toHaveBeenCalledWith('PicoFerm linked to brewer.'))
  expect(current.revision).toBe(2)
})
it('accepts safe standalone origins and restricts stock addresses to private IPv4', () => {
  expect(draftLanAddress('https://10.1.2.3:8443/')).toBe('https://10.1.2.3:8443/')
  expect(draftLanAddress('http://brew.local:8080')).toBe('http://brew.local:8080')
  expect(draftLanAddress('http://brew.local', 'stock')).toBe('')
  expect(draftLanAddress('https://[fd12::42]:444')).toBe('https://[fd12::42]:444')
  expect(draftLanAddress('http://172.32.0.1', 'stock')).toBe('')
  expect(draftLanAddress('http://172.31.4.5:80', 'stock')).toBe('http://172.31.4.5:80')
  expect(draftLanAddress('https://10.1.2.3', 'stock')).toBe('')
  for (const url of [
    'http://192.168.1.1:99999',
    'http://010.1.1.1',
    'http://user@10.1.1.1',
    'http://10.1.1.1/key',
    'http://10.1.1.1/?key=x',
    'http://10.1.1.1/#token',
  ])
    expect(draftLanAddress(url)).toBe('')
})
