// @vitest-environment jsdom
import { createElement } from 'react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import type { AISettings, TapList } from '../types'
import { HubContext, type HubState } from '../context'
import { starterLooks } from '../lib/boardDesign'
import BoardDesigner from './BoardDesigner'

const list: TapList = {
  name: 'Garage',
  taps: 2,
  guest_board: true,
  revision: 3,
  kegs: [
    {
      id: 'porter',
      name: 'Porter',
      brewery: '',
      style: 'Robust Porter',
      description: '',
      abv: 5.8,
      ibu: 28,
      label: '',
      state: 'tapped',
      tap: 1,
      liters: null,
      filled_on: '',
      notes: '',
      tapped_at: null,
      finished_at: null,
      created_at: '2026-01-01T00:00:00Z',
      revision: 1,
    },
  ],
}
const settings: AISettings = {
  provider: 'openai',
  auth_mode: 'api_key',
  model: 'm',
  key_configured: true,
  enabled: true,
}
const chalkboard = starterLooks[1].design
const night = { ...starterLooks[3].design, hidden: ['ibu'] }
const hub = {
  session: { demo: false, authenticated: true },
  notify: vi.fn(),
  navigate: vi.fn(),
} as unknown as HubState
const reply = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status })
let replies: Record<string, () => Response | Promise<Response>>
const sent: { path: string; body: Record<string, unknown> }[] = []
beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  sent.length = 0
  replies = { '/taps': () => reply(list), '/ai/settings': () => reply(settings) }
  vi.stubGlobal('fetch', async (url: string, init?: RequestInit) => {
    const path = url.replace('/api/v1', '')
    if (init?.body) sent.push({ path, body: JSON.parse(String(init.body)) })
    return replies[path]()
  })
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  vi.clearAllMocks()
})
function open() {
  render(createElement(HubContext.Provider, { value: hub }, createElement(BoardDesigner)))
  return screen.findByRole('region', { name: 'Preview' })
}
const ask = (prompt: string) => {
  fireEvent.change(screen.getByRole('textbox'), { target: { value: prompt } })
  fireEvent.click(screen.getByRole('button', { name: 'Try it' }))
}
const press = (name: string | RegExp) => fireEvent.click(screen.getByRole('button', { name }))

it('changes the preview with the assistant and saves only when asked', async () => {
  let answer = (_: Response) => {}
  replies['/ai/assist'] = () => new Promise<Response>((resolve) => (answer = resolve))
  replies['/taps/design'] = () => reply({ ...list, design: night, revision: 4 })
  const preview = await open()
  expect(preview.textContent).toContain('28 IBU')
  ask('Darker')
  await screen.findByText(/This can take a minute/)
  // Typing ahead is kept when the answer arrives.
  fireEvent.change(screen.getByRole('textbox'), { target: { value: 'Bigger' } })
  answer(reply({ text: 'Darker.', design: night, limitations: [] }))
  await screen.findByText('Darker.')
  expect(screen.getByText(/Only Standard keeps the original one/)).toBeTruthy()
  expect(screen.getByRole('textbox')).toHaveProperty('value', 'Bigger')
  expect(sent).toEqual([{ path: '/ai/assist', body: { mode: 'board', prompt: 'Darker' } }])
  expect(preview.textContent).toContain('Preview only. Guests still see the saved look.')
  expect(preview.textContent).not.toContain('28 IBU')

  // The next request builds on what is in the preview.
  press('Try it')
  await waitFor(() => expect(sent).toHaveLength(2))
  expect(sent[1].body.design).toEqual(night)
  expect(screen.queryByText('Darker.')).toBeNull()
  answer(reply({ text: 'Bigger.', design: night, limitations: [] }))
  await screen.findByText('Bigger.')
  expect(screen.queryByText(/Only Standard/)).toBeNull()
  expect(screen.getByRole('textbox')).toHaveProperty('value', '')
  press('Save look')
  await screen.findByText('Saved. Guests see this look.')
  expect(sent[2]).toEqual({ path: '/taps/design', body: { design: night, revision: 3 } })

  // The look guests had before is still one step away.
  press('Go back to the previous look')
  expect(preview.querySelector('[data-layout]')).toBeNull()
  expect(preview.textContent).toContain('Preview only.')
})

it('submits a board design to a local server without an API key', async () => {
  replies['/ai/settings'] = () => reply({ ...settings, provider: 'local', key_configured: false })
  replies['/ai/assist'] = () => reply({ text: 'Chalkboard.', design: chalkboard, limitations: [] })
  const preview = await open()
  ask('Use a chalkboard look')
  await screen.findByText('Chalkboard.')
  expect(sent).toEqual([
    { path: '/ai/assist', body: { mode: 'board', prompt: 'Use a chalkboard look' } },
  ])
  expect(preview.querySelector('[data-borders="dashed"]')).toBeTruthy()
})

it('works without AI, and shows hidden details again', async () => {
  replies['/ai/settings'] = () => reply({ ...settings, enabled: false })
  replies['/taps'] = () => reply({ ...list, guest_board: false, design: night })
  const preview = await open()
  expect(screen.queryByRole('textbox')).toBeNull()
  expect(screen.getByText(/turn on AI in Settings/)).toBeTruthy()
  expect(preview.textContent).toContain('Saved. The guest board is off.')
  expect(screen.getByText('Hidden from guests: IBU')).toBeTruthy()
  press('Show IBU')
  expect(preview.textContent).toContain('28 IBU')
  expect(screen.queryByText(/Hidden from guests/)).toBeNull()
  expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Undo' }))
  press(/^Chalkboard/)
  expect(preview.querySelector('[data-borders="dashed"]')).toBeTruthy()
  press('Undo')
  press('Undo')
  expect(screen.getByText('Hidden from guests: IBU')).toBeTruthy()
  expect(screen.getByRole('button', { name: 'Save look' }).getAttribute('aria-disabled')).toBe(
    'true'
  )
  press('Save look')
  expect(sent).toEqual([])
})

it('recovers an unsubmitted request and private preview after reopening without publishing', async () => {
  const confirm = vi.fn(() => false)
  vi.stubGlobal('confirm', confirm)
  await open()
  press(/^Late shift/)
  fireEvent.change(screen.getByRole('textbox'), { target: { value: 'Bigger lettering' } })
  cleanup()
  const preview = await open()
  await waitFor(() =>
    expect(screen.getByRole('textbox')).toHaveProperty('value', 'Bigger lettering')
  )
  expect(preview.querySelector('[data-layout="cards"]')).toBeTruthy()
  expect(confirm).not.toHaveBeenCalled()
  expect(sent).toEqual([])
  press(/Discard draft/i)
  expect(screen.getByRole('textbox')).toHaveProperty('value', '')
  expect(preview.querySelector('[data-layout]')).toBeNull()
})

it('keeps a newer published design when recovering a prompt-only stale draft', async () => {
  await open()
  fireEvent.change(screen.getByRole('textbox'), { target: { value: 'More contrast' } })
  cleanup()
  replies['/taps'] = () => reply({ ...list, revision: 4, design: chalkboard })
  const preview = await open()
  await screen.findByRole('button', { name: /Restore draft/i })
  expect(screen.getByRole('textbox')).toHaveProperty('value', '')
  press(/Restore draft/i)
  expect(screen.getByRole('textbox')).toHaveProperty('value', 'More contrast')
  expect(preview.querySelector('[data-borders="dashed"]')).toBeTruthy()
  expect(screen.getByRole('button', { name: 'Save look' }).getAttribute('aria-disabled')).toBe(
    'true'
  )
  expect(sent).toEqual([])
})

it('keeps an unsubmitted request private after its preview is published', async () => {
  await open()
  press(/^Chalkboard/)
  fireEvent.change(screen.getByRole('textbox'), { target: { value: 'Try bronze tap numbers' } })
  const published = { ...list, revision: 4, design: chalkboard }
  replies['/taps/design'] = () => reply(published)
  press('Save look')
  await screen.findByText('Saved. Guests see this look.')
  cleanup()
  replies['/taps'] = () => reply(published)
  await open()
  await waitFor(() =>
    expect(screen.getByRole('textbox')).toHaveProperty('value', 'Try bronze tap numbers')
  )
  expect(sent).toHaveLength(1)
  expect(sent[0].path).toBe('/taps/design')
})

it('keeps the request and the look when something fails', async () => {
  const preview = await open()
  press(/^Chalkboard/)
  replies['/ai/assist'] = () => reply({ text: 'Done.', design: chalkboard, limitations: [] })
  ask('Same again')
  await screen.findByText('Done.')
  function fail(code: string, message: string, status = 502) {
    return () => reply({ error: { code, message } }, status)
  }
  const unavailable = 'Guest board design unavailable (the AI provider could not be reached)'
  replies['/ai/assist'] = fail('ai_provider', unavailable)
  ask('Darker')
  await screen.findByText(unavailable)
  expect(screen.queryByText('Done.')).toBeNull()
  expect(screen.getByRole('textbox')).toHaveProperty('value', 'Darker')
  const invalidDesign = 'The AI response did not include a usable guest board design.'
  replies['/ai/assist'] = fail('ai_design', invalidDesign)
  press('Try it')
  await screen.findByText(invalidDesign)
  replies['/ai/assist'] = fail('ai_not_configured', 'configure AI in Settings first', 409)
  press('Try it')
  await screen.findByText(/AI is off/)
  replies['/ai/assist'] = () => Promise.reject(new TypeError('Failed to fetch'))
  press('Try it')
  await screen.findByText(/Can’t reach the Hub/)

  replies['/taps/design'] = () => reply({ error: { code: 'conflict', message: 'Changed' } }, 409)
  replies['/taps'] = () => reply({ ...list, revision: 9 })
  press('Save look')
  await screen.findByText(/changed somewhere else/)
  expect(preview.querySelector('[data-borders="dashed"]')).toBeNull()
  press(/Restore draft/i)
  expect(preview.querySelector('[data-borders="dashed"]')).toBeTruthy()
  replies['/taps/design'] = () => reply({ ...list, design: chalkboard, revision: 10 })
  press('Save look')
  await screen.findByText('Saved. Guests see this look.')
  expect(sent[sent.length - 1].body.revision).toBe(9)
})
