// @vitest-environment jsdom
import { createElement as h } from 'react'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { HubContext, type HubState } from '../context'
import type { DeviceSettings } from '../types'
import { DevicePreferences } from './DevicePreferences'

let saved: Partial<DeviceSettings>
const originalShowModal = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'showModal')
const patches: Partial<DeviceSettings>[] = []
const notify = vi.fn()
function open(id: string) {
  const hub = {
    session: { authenticated: true, demo: false },
    devices: [{ id, model: 'pico-s', online: true, adapter: 'simulator' }],
    notify,
  } as unknown as HubState
  return render(
    h(HubContext.Provider, { value: hub }, h(DevicePreferences, { id, onClose: vi.fn() }))
  )
}

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  patches.length = 0
  saved = { temperature_unit: 'F', language: 'en', detailed_status: false }
  notify.mockClear()
  Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {
    configurable: true,
    value(this: HTMLDialogElement) {
      this.open = true
    },
  })
  vi.stubGlobal('fetch', async (url: string, options: RequestInit) => {
    expect(url).toMatch(/\/devices\/[^/]+\/settings$/)
    if (options.method === 'PATCH') {
      const patch = JSON.parse(String(options.body)) as Partial<DeviceSettings>
      patches.push(patch)
      saved = { ...saved, ...patch }
    }
    return new Response(JSON.stringify({ ...saved, unrecognized: 'private-device-field' }), {
      headers: { 'Content-Type': 'application/json' },
    })
  })
})
afterEach(() => {
  cleanup()
  if (originalShowModal)
    Object.defineProperty(HTMLDialogElement.prototype, 'showModal', originalShowModal)
  else Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal')
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

it('restores edits only for the same device and sends only the changed preference on Save', async () => {
  let view = open('one')
  fireEvent.change(await screen.findByLabelText('Front-panel language'), {
    target: { value: 'es' },
  })
  view.unmount()
  view = open('two')
  expect(((await screen.findByLabelText('Front-panel language')) as HTMLSelectElement).value).toBe(
    'en'
  )
  view.unmount()
  view = open('one')
  const field = await screen.findByLabelText('Front-panel language')
  await waitFor(() => expect((field as HTMLSelectElement).value).toBe('es'))
  expect(patches).toEqual([])
  expect(JSON.stringify(localStorage)).not.toContain('private-device-field')
  fireEvent.click(screen.getByRole('button', { name: 'Save preferences' }))
  await waitFor(() => expect(notify).toHaveBeenCalledWith('Device preferences saved.'))
  expect(patches).toEqual([{ language: 'es' }])
  view.unmount()
  open('one')
  expect(((await screen.findByLabelText('Front-panel language')) as HTMLSelectElement).value).toBe(
    'es'
  )
  expect(screen.queryByRole('button', { name: /discard draft/i })).toBeNull()
})
