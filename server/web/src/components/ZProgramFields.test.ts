// @vitest-environment jsdom
import { createElement, useState } from 'react'
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { HubContext, type HubState } from '../context'
import { activeZStep, zProgramLabelLimit } from '../lib/zProgram'
import type { Capabilities, ZProgram } from '../types'
import { ZProgramFields, type ZProgramText } from './ZProgramFields'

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

it('restores incomplete library fields with validity and keeps them with their step when reordered', () => {
  const hub = { profiles: [], unit: 'C' } as unknown as HubState
  const initial: ZProgram = {
    Name: 'Two rests',
    IsBeer: true,
    UsePicoPakMode: false,
    Steps: [
      { StepType: 1, Location: 2, Time: 60, Drain: 0, Temp: null, Name: 'First' },
      activeZStep('Second', 2, 68, 120),
    ],
  }
  let snapshot: { program: ZProgram; text: ZProgramText } = { program: initial, text: [] }
  function Editor() {
    const [program, update] = useState(snapshot.program)
    const [text, setText] = useState(snapshot.text)
    snapshot = { program, text }
    return createElement(ZProgramFields, {
      program,
      update,
      inputText: text,
      onInputTextChange: setText,
      confirmSample: false,
    })
  }
  const open = () =>
    render(createElement(HubContext.Provider, { value: hub }, createElement(Editor)))
  const fields = (label: string) =>
    screen.getAllByLabelText<HTMLInputElement>(label, { exact: true })
  const view = open()
  fireEvent.change(fields('Hold (min:sec)')[0], { target: { value: '2:' } })
  fireEvent.change(fields('Target (°C)')[0], { target: { value: '-' } })
  expect(fields('Hold (min:sec)')[0].checkValidity()).toBe(false)
  expect(fields('Target (°C)')[0].checkValidity()).toBe(false)
  view.unmount()
  snapshot = JSON.parse(JSON.stringify(snapshot))
  open()
  expect(fields('Hold (min:sec)')[0].value).toBe('2:')
  expect(fields('Target (°C)')[0].value).toBe('-')
  fireEvent.click(screen.getByRole('button', { name: 'Move step 1 down' }))
  expect(fields('Step name')[1].value).toBe('First')
  expect(fields('Hold (min:sec)')[1].value).toBe('2:')
  expect(fields('Target (°C)')[1].checkValidity()).toBe(false)
  fireEvent.change(fields('Hold (min:sec)')[1], { target: { value: '2:07' } })
  fireEvent.change(fields('Target (°C)')[1], { target: { value: '' } })
  expect(fields('Hold (min:sec)')[1].checkValidity()).toBe(true)
  expect(fields('Target (°C)')[1].checkValidity()).toBe(true)
  expect(snapshot.program.Steps[1]).toMatchObject({ Name: 'First', Time: 127, Temp: null })
})
