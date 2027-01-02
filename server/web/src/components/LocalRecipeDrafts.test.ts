// @vitest-environment jsdom
import { createElement } from 'react'
import { cleanup, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, expect, it } from 'vitest'
import { HubContext, type HubState } from '../context'
import { clearOwnerAuthoringDrafts, writeDraft } from '../lib/authoringDrafts'
import { LocalRecipeDrafts } from './LocalRecipeDrafts'

const copy = '/recipes/new?mode=batch&draft=one'
function mount(demo: boolean) {
  return render(
    createElement(
      HubContext.Provider,
      { value: { session: { authenticated: true, demo } } as HubState },
      createElement(LocalRecipeDrafts)
    )
  )
}
function entry(scope: string, record: string, name: string, demo = false, id = 'writer') {
  writeDraft(
    localStorage,
    { demo, scope, record },
    { id, revision: '1', updatedAt: Date.now(), value: { recipe: { name } } }
  )
}
beforeEach(() => {
  clearOwnerAuthoringDrafts(false)
  clearOwnerAuthoringDrafts(true)
})
afterEach(cleanup)

it('makes copied recipes reachable without history and links competing edits to the same editor', () => {
  entry('ingredient-recipe', copy, 'Amber copy')
  entry('ingredient-recipe', copy, 'Amber copy', false, 'second writer')
  entry('native-program', '/recipes/bock', 'Bock')
  entry('recipe-import', 'json', '')
  entry('ingredient-recipe', '/recipes/demo-only', 'Demo fields', true)
  entry('brew-notes', '/recipes/unrelated', 'Journal fields')
  mount(false)
  const panel = within(screen.getByRole('region', { name: 'Recipe drafts on this browser' }))
  expect(panel.getAllByRole('link')).toHaveLength(3)
  expect(panel.getByRole('link', { name: /Amber copy/ }).getAttribute('href')).toBe('#' + copy)
  expect(panel.getByRole('link', { name: /Recipe import/ }).getAttribute('href')).toBe(
    '#/recipes?import=json'
  )
  expect(panel.getByRole('link', { name: /Bock/ }).getAttribute('href')).toBe('#/recipes/bock')
})

it('shows a fresh library without a draft panel after successful owner-sign-out cleanup', () => {
  entry('z-program', '/recipes/z', 'Owner fields')
  entry('ingredient-recipe', '/recipes/demo-recipe', 'Demo fields', true)
  clearOwnerAuthoringDrafts(false)
  const owner = mount(false)
  expect(screen.queryByRole('region', { name: 'Recipe drafts on this browser' })).toBeNull()
  owner.unmount()
  mount(true)
  expect(screen.getByRole('link', { name: /Demo fields/ })).toBeTruthy()
})
