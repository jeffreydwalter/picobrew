// @vitest-environment jsdom
import { createElement } from 'react'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { HubContext, type HubState } from '../context'
import type { MachineRecipe } from '../types'
import { InstalledProgramDialog } from './InstalledProgramDialog'

const original: MachineRecipe = {
  id: 'porter',
  name: 'Porter',
  steps: [{ name: 'Mash', location: 2, target_f: 149, minutes: 45, drain_minutes: 1 }],
}
const request = vi.fn<typeof fetch>()
const originalShow = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'showModal')
beforeEach(() => {
  Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {
    configurable: true,
    value(this: HTMLDialogElement) {
      this.open = true
    },
  })
  window.localStorage.clear()
  window.sessionStorage.clear()
  request.mockReset().mockResolvedValue(new Response('{}'))
  vi.stubGlobal('fetch', request)
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  if (originalShow) Object.defineProperty(HTMLDialogElement.prototype, 'showModal', originalShow)
  else Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal')
})
function open(deviceID = 'pro', initial = original) {
  const hub = {
    session: { authenticated: true },
    devices: [{ id: deviceID, online: true, status: { ready: true } }],
    unit: 'F',
    profiles: [],
    notify: vi.fn(),
  } as unknown as HubState
  const saved = vi.fn()
  const view = render(
    createElement(
      HubContext.Provider,
      { value: hub },
      createElement(InstalledProgramDialog, {
        deviceID,
        initial,
        onClose: () => view.unmount(),
        onSaved: saved,
      })
    )
  )
  return saved
}
const field = (label: string) => screen.getByLabelText(label) as HTMLInputElement
const button = (name: string | RegExp) => screen.getByRole('button', { name })
const close = () => fireEvent.click(button('Close'))

it('restores the edited slot on its original brewer, then clears it after a verified manual write', async () => {
  open()
  fireEvent.change(field('Saved program name'), { target: { value: 'Weekend porter' } })
  close()
  open('other')
  expect(field('Saved program name').value).toBe('Porter')
  close()
  open('pro', { ...original, id: 'other-slot' })
  expect(field('Saved program name').value).toBe('Porter')
  close()
  const saved = open()
  await waitFor(() => expect(field('Saved program name').value).toBe('Weekend porter'))
  expect(request).not.toHaveBeenCalled()
  fireEvent.click(button('Save to machine'))
  await waitFor(() => expect(saved).toHaveBeenCalledOnce())
  expect(request).toHaveBeenCalledTimes(1)
  const [url, options] = request.mock.calls[0]
  expect(url).toBe('/api/v1/devices/pro/recipes/porter')
  expect(options?.method).toBe('PUT')
  expect(JSON.parse(String(options?.body))).toEqual({
    recipe: { ...original, name: 'Weekend porter' },
    expected: original,
  })
  open()
  expect(field('Saved program name').value).toBe('Porter')
  expect(screen.queryByRole('button', { name: /restore draft/i })).toBeNull()
})

it('keeps older edits separate when the brewer changed and allows discarding them', async () => {
  open()
  fireEvent.change(field('Saved program name'), { target: { value: 'Unfinished porter' } })
  close()
  open('pro', { ...original, name: 'Recipe from brewer' })
  expect(field('Saved program name').value).toBe('Recipe from brewer')
  fireEvent.click(await screen.findByRole('button', { name: /restore draft/i }))
  await waitFor(() => expect(field('Saved program name').value).toBe('Unfinished porter'))
  fireEvent.click(button(/discard draft/i))
  await waitFor(() => expect(field('Saved program name').value).toBe('Recipe from brewer'))
  expect(request).not.toHaveBeenCalled()
})

it('preserves incomplete Z input without converting its value or writing the previous duration', async () => {
  // Unused top-level Go slices marshal as null for Program Maker slots.
  const z = {
    ...original,
    steps: null,
    z_program: {
      Name: 'Porter',
      IsBeer: true,
      UsePicoPakMode: false,
      Steps: [{ Name: 'Mash', StepType: 1, Location: 2, Temp: 64, Time: 2400, Drain: 0 }],
    },
  } as unknown as MachineRecipe
  open('z', z)
  fireEvent.change(field('Hold (min:sec)'), { target: { value: '7:' } })
  close()
  open('z', z)
  await waitFor(() => expect(field('Hold (min:sec)').value).toBe('7:'))
  expect(field('Hold (min:sec)').checkValidity()).toBe(false)
  fireEvent.click(button('Save to machine'))
  expect(request).not.toHaveBeenCalled()
})

it('requires a fresh machine copy after an uncertain write, including after leaving', async () => {
  request.mockResolvedValueOnce(
    new Response(
      JSON.stringify({ error: { code: 'receipt_error', message: 'Check the machine copy.' } }),
      { status: 500 }
    )
  )
  open()
  fireEvent.change(field('Saved program name'), { target: { value: 'Updated porter' } })
  fireEvent.click(button('Save to machine'))
  await screen.findByRole('button', { name: 'Reload current machine copy' })
  close()
  open()
  await waitFor(() => expect(field('Saved program name').value).toBe('Updated porter'))
  expect(screen.queryByRole('button', { name: 'Save to machine' })).toBeNull()
  expect(request).toHaveBeenCalledTimes(1)
  request.mockResolvedValueOnce(
    new Response(JSON.stringify({ recipes: [{ ...original, name: 'Verified on brewer' }] }))
  )
  fireEvent.click(button('Reload current machine copy'))
  await waitFor(() => expect(field('Saved program name').value).toBe('Verified on brewer'))
  expect(request.mock.calls.map(([, options]) => options?.method)).toEqual(['PUT', 'GET'])
  close()
  open('pro', { ...original, name: 'Verified on brewer' })
  expect(screen.queryByRole('button', { name: /restore draft/i })).toBeNull()
})
