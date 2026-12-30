// @vitest-environment jsdom
import { createElement } from 'react'
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { HubContext, type HubState } from '../context'
import { activeZStep, zProgramLabelLimit } from '../lib/zProgram'
import type { Capabilities } from '../types'
import { ZProgramFields } from './ZProgramFields'

afterEach(cleanup)

it('preserves full library labels and applies the connected Z label limit to both inputs', () => {
  const name = 'Single Step Infusion Mash'
  const program = { Name: name, Steps: [activeZStep(name)], IsBeer: true, UsePicoPakMode: false }
  const hub = { profiles: [], unit: 'F' } as unknown as HubState
  const renderFields = (machineLabelLimit?: number) =>
    createElement(
      HubContext.Provider,
      { value: hub },
      createElement(ZProgramFields, {
        program,
        update: vi.fn(),
        confirmSample: false,
        machineLabelLimit,
      })
    )
  const view = render(renderFields())
  const title = screen.getByLabelText<HTMLInputElement>('Program name')
  const step = screen.getByLabelText<HTMLInputElement>('Step name')
  expect(title.value).toBe(name)
  expect(step.value).toBe(name)
  expect(title.maxLength).toBe(31)
  expect(step.maxLength).toBe(31)
  expect(step.checkValidity()).toBe(true)
  expect(screen.getByText(/Names longer than 20/)).toBeTruthy()

  const caps = { model: 'z-series', z_program_maker: true } as Capabilities
  for (const [reported, expected] of [
    [undefined, 20],
    [25, 25],
    [31, 31],
    [40, 31],
  ] as const) {
    view.rerender(renderFields(zProgramLabelLimit({ ...caps, z_program_label_bytes: reported })))
    expect(title.maxLength).toBe(expected)
    expect(step.maxLength).toBe(expected)
    expect(step.checkValidity()).toBe(expected >= name.length)
    expect(screen.queryByText(/Names longer than 20/)).toBeNull()
  }
})
