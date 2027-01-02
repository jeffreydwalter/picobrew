// @vitest-environment jsdom
import { createElement, useState } from 'react'
import { afterAll, afterEach, beforeAll, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import type { Ingredient } from '../types'
import { newRecipe } from '../lib/utils'
import { ConditioningFields, emptyWaterCalculator, FermentationPlan } from './FermentationPlan'
import { HubContext, type HubState } from '../context'

const originalShowModal = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'showModal')
beforeAll(() => {
  if (!originalShowModal) {
    Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true
      },
    })
  }
})
afterEach(cleanup)
afterAll(() => {
  if (!originalShowModal) Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal')
})

it.each([
  { existing: [], name: 'Starting keg water' },
  {
    existing: [
      { name: 'Well water', kind: 'water', amount: 1, unit: 'L', use: 'sparge', minutes: 20 },
    ],
    name: 'Well water',
  },
])('marks estimated water as the full starting charge', ({ existing, name }) => {
  const change = vi.fn()
  const recipe = { ...newRecipe(), boil_liters: 6, ingredients: existing as Ingredient[] }
  function WaterPanel() {
    const [calculator, onCalculatorChange] = useState(emptyWaterCalculator)
    return createElement(FermentationPlan, { recipe, change, calculator, onCalculatorChange })
  }
  render(createElement(WaterPanel))
  fireEvent.change(screen.getByLabelText('Grain absorption (L/kg)'), { target: { value: '0' } })
  fireEvent.change(screen.getByLabelText('Equipment loss (L)'), { target: { value: '1' } })
  expect(change).not.toHaveBeenCalled()
  fireEvent.click(screen.getByRole('button', { name: /Use .* of water/ }))
  expect(change).toHaveBeenCalledWith({
    ingredients: [{ name, amount: 7, kind: 'water', unit: 'L', use: 'starting keg', minutes: 0 }],
  })
})

it('asks before replacing an existing fermentation plan and preserves its stages on Cancel', () => {
  const recipe = {
    ...newRecipe(),
    fermentation: [{ name: 'My custom stage', target_c: 18, days: 5 }],
  }
  const change = vi.fn()
  const hub = { unit: 'C' } as HubState
  render(
    createElement(
      HubContext.Provider,
      { value: hub },
      createElement(ConditioningFields, { recipe, change })
    )
  )
  const preset = screen.getByLabelText('Apply fermentation preset')
  fireEvent.change(preset, { target: { value: 'lager' } })
  const dialog = screen.getByRole('dialog', { name: 'Replace the fermentation stages?' })
  fireEvent.click(within(dialog).getByRole('button', { name: 'Cancel' }))
  expect(change).not.toHaveBeenCalled()
  expect(screen.getByDisplayValue('My custom stage')).toBeTruthy()
  fireEvent.change(preset, { target: { value: 'ale' } })
  fireEvent.click(screen.getByRole('button', { name: 'Replace stages' }))
  expect(change).toHaveBeenCalledExactlyOnceWith({
    fermentation: [
      { name: 'Primary fermentation', target_c: 20, days: 10 },
      { name: 'Crash chill', target_c: (44 - 32) / 1.8, days: 0 },
    ],
  })
})
