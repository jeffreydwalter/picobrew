// @vitest-environment jsdom
import { createElement } from 'react'
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import {
  cleanup,
  configure,
  fireEvent,
  getConfig,
  render,
  screen,
  waitFor,
} from '@testing-library/react'
import App from '../App'
import { newRecipe } from '../lib/utils'
import type { Recipe } from '../types'

const profile = {
  id: 'pico-s',
  name: 'Pico S',
  batch_liters: 5,
  efficiency: 70,
  max_steps: 15,
  max_target_c: 100,
  max_grain_kg: 2,
  hop_slots: 4,
  control_supported: true,
  notes: '',
}

let saved: Recipe
const writes = vi.fn<(method: string, path: string, body: Recipe) => void>()
const notifyConfirm = vi.fn(() => false)

// The real App lazy-loads its route on first mount, including after reopening.
const defaultWait = getConfig().asyncUtilTimeout
beforeAll(() => configure({ asyncUtilTimeout: 15000 }))
afterAll(() => configure({ asyncUtilTimeout: defaultWait }))

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  writes.mockClear()
  notifyConfirm.mockClear()
  saved = { ...newRecipe(), id: 'home-pale', name: 'Home pale', revision: 4 }
  vi.spyOn(window, 'confirm').mockImplementation(notifyConfirm)
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  vi.stubGlobal('fetch', async (path: string, options?: RequestInit) => {
    const url = new URL(path, window.location.href)
    const method = options?.method || 'GET'
    if (method !== 'GET') {
      const body = JSON.parse(String(options?.body || '{}'))
      writes(method, url.pathname, body)
      if (method !== 'PUT' || url.pathname !== '/api/v1/recipes/home-pale')
        throw new Error('Unexpected write to ' + url.pathname)
      saved = { ...body, id: saved.id, revision: saved.revision + 1 }
      return Response.json(saved)
    }
    switch (url.pathname) {
      case '/api/v1/auth/session':
        return Response.json({ authenticated: true, csrf_token: 'test', version: 'test' })
      case '/api/v1/profiles':
        return Response.json([profile])
      case '/api/v1/recipes':
        return Response.json([saved])
      case '/api/v1/recipes/home-pale':
        return Response.json(saved)
      default:
        return Response.json([])
    }
  })
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

function open(route: string) {
  history.replaceState(null, '', '/#' + route)
  render(createElement(App))
}

function reopen() {
  cleanup()
  render(createElement(App))
}

async function change(label: string | RegExp, value: string) {
  const field = await screen.findByLabelText(label, {}, { timeout: 15000 })
  fireEvent.change(field, { target: { value } })
}

describe('recoverable recipe editing', { timeout: 30000 }, () => {
  it('resumes the guide at the last step with its ingredient inputs intact', async () => {
    open('/recipes/new')
    await change('Recipe name', 'Kitchen stout')
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
    await change('Grain', 'Chocolate malt')
    await change('Weight (kg)', '0.23')
    reopen()
    await screen.findByDisplayValue('Chocolate malt')
    expect(screen.getByDisplayValue('0.23')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Previous' }))
    expect(screen.getByDisplayValue('Kitchen stout')).toBeTruthy()
    expect(writes).not.toHaveBeenCalled()
    expect(notifyConfirm).not.toHaveBeenCalled()
  })

  it('resumes advanced editing after carrying a named guide into it', async () => {
    open('/recipes/new')
    await change('Recipe name', 'Kitchen porter')
    fireEvent.click(screen.getByRole('button', { name: 'Advanced editor' }))
    await change('Description', 'Carried from my guide')
    reopen()
    await screen.findByDisplayValue('Carried from my guide')
    expect(screen.getByDisplayValue('Kitchen porter')).toBeTruthy()
    expect(writes).not.toHaveBeenCalled()
  })

  it('retains raw tags and unfinished metadata after an unsuccessful batch recipe save', async () => {
    open('/recipes/new?mode=batch')
    await change('Recipe name', 'Summer ale')
    await change('Tags', 'summer, weekend, ')
    await change(/Additional recipe metadata/, '{"efficiency":')
    fireEvent.click(screen.getByRole('button', { name: 'Save recipe' }))
    await screen.findByRole('alert')
    expect(writes).not.toHaveBeenCalled()
    reopen()
    await screen.findByDisplayValue('Summer ale')
    expect((screen.getByLabelText('Tags') as HTMLInputElement).value).toBe('summer, weekend, ')
    expect((screen.getByLabelText(/Additional recipe metadata/) as HTMLTextAreaElement).value).toBe(
      '{"efficiency":'
    )
  })

  it('restores water calculator inputs without applying them to a recipe', async () => {
    open('/recipes/home-pale')
    await change('Grain absorption (L/kg)', '0.95')
    await change('Equipment loss (L)', '1.2')
    reopen()
    await screen.findByDisplayValue('0.95')
    expect(screen.getByDisplayValue('1.2')).toBeTruthy()
    expect(writes).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: /^Actions$/ }))
    fireEvent.click(screen.getByRole('menuitem', { name: 'Save recipe' }))
    await waitFor(() => expect(saved.revision).toBe(5))
    expect(saved.ingredients).toEqual([])
    expect(saved).not.toHaveProperty('calculator')
    expect((screen.getByLabelText('Grain absorption (L/kg)') as HTMLInputElement).value).toBe('')
  })

  it('recovers an existing recipe locally and clears its draft after a successful save', async () => {
    open('/recipes/home-pale')
    await screen.findByDisplayValue('Home pale')
    await change('Recipe name', 'Edited home pale')
    reopen()
    await screen.findByDisplayValue('Edited home pale')
    expect(writes).not.toHaveBeenCalled()
    fireEvent.click(screen.getByRole('button', { name: /^Actions$/ }))
    fireEvent.click(screen.getByRole('menuitem', { name: 'Save recipe' }))
    await waitFor(() => expect(saved.revision).toBe(5))
    expect(writes).toHaveBeenCalledExactlyOnceWith(
      'PUT',
      '/api/v1/recipes/home-pale',
      expect.objectContaining({ name: 'Edited home pale', revision: 4 })
    )
    await screen.findByText('Recipe saved to your library.')
    saved = { ...saved, name: 'Latest server revision', revision: 6 }
    reopen()
    await screen.findByDisplayValue('Latest server revision')
    expect(screen.queryByRole('button', { name: /discard.*draft/i })).toBeNull()
  })
})
