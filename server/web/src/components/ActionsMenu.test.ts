// @vitest-environment jsdom
import { createElement as h } from 'react'
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ActionsMenu, type ActionItem } from './ActionsMenu'

afterEach(cleanup)

function renderMenu(items: ActionItem[], label?: string) {
  render(
    h(
      'div',
      null,
      h('button', null, 'Previous'),
      h(ActionsMenu, { items, label }),
      h('button', null, 'Next')
    )
  )
  return screen.getByRole('button', { name: label ?? 'Actions' })
}

describe('Actions menu', () => {
  it('opens from either arrow key and navigates across group headings without focusing them', async () => {
    const user = userEvent.setup()
    const trigger = renderMenu([
      { label: 'Edit', onSelect: vi.fn() },
      {
        label: 'Export',
        items: [
          { label: 'Download JSON', href: '/export.json', download: 'recipe.json' },
          { label: 'Open journal', href: '#/history', target: '_blank' },
        ],
      },
    ])
    expect(trigger.getAttribute('aria-haspopup')).toBe('menu')
    expect(trigger.getAttribute('aria-expanded')).toBe('false')
    trigger.focus()
    await user.keyboard('{ArrowUp}')
    const menu = screen.getByRole('menu')
    expect(trigger.getAttribute('aria-expanded')).toBe('true')
    const group = within(menu).getByRole('group', { name: 'Export' })
    const last = within(group).getByRole('menuitem', { name: 'Open journal' })
    expect(document.activeElement).toBe(last)
    await user.keyboard('{ArrowDown}')
    const first = within(menu).getByRole('menuitem', { name: 'Edit' })
    expect(document.activeElement).toBe(first)
    await user.keyboard('{ArrowDown}')
    expect(document.activeElement).toBe(
      within(group).getByRole('menuitem', { name: 'Download JSON' })
    )
    await user.keyboard('{End}')
    expect(document.activeElement).toBe(last)
    await user.keyboard('{Home}')
    expect(document.activeElement).toBe(first)
    await user.keyboard('{Escape}')
    expect(document.activeElement).toBe(trigger)
    expect(screen.queryByRole('menu')).toBeNull()
    await user.keyboard('{ArrowDown}')
    expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'Edit' }))
  })

  it('lets Tab and Shift+Tab leave the menu in document order', async () => {
    const user = userEvent.setup()
    const trigger = renderMenu([{ label: 'Edit', onSelect: vi.fn() }])
    for (const shift of [false, true]) {
      await user.click(trigger)
      expect(document.activeElement).toBe(screen.getByRole('menuitem', { name: 'Edit' }))
      await user.tab({ shift })
      expect(screen.queryByRole('menu')).toBeNull()
      expect(document.activeElement).toBe(
        screen.getByRole('button', { name: shift ? 'Previous' : 'Next' })
      )
    }
  })

  it('dismisses on an outside click and preserves the destination’s focus', async () => {
    const user = userEvent.setup()
    const trigger = renderMenu([{ label: 'Edit', onSelect: vi.fn() }], 'Recipe actions')
    await user.click(trigger)
    const next = screen.getByRole('button', { name: 'Next' })
    await user.click(next)
    expect(screen.queryByRole('menu')).toBeNull()
    expect(document.activeElement).toBe(next)
  })

  it('keeps disabled actions discoverable without running them or following disabled links', async () => {
    const user = userEvent.setup()
    const save = vi.fn()
    const trigger = renderMenu([
      { label: 'Save', onSelect: save, disabled: true },
      { label: 'Export', href: '#export', disabled: true },
      { label: 'Cancel', onSelect: vi.fn() },
    ])
    await user.click(trigger)
    const disabled = screen.getByRole('menuitem', { name: 'Save' })
    expect(document.activeElement).toBe(disabled)
    expect(disabled.getAttribute('aria-disabled')).toBe('true')
    await user.keyboard('{Enter}')
    await user.click(disabled)
    expect(save).not.toHaveBeenCalled()
    await user.keyboard('{ArrowDown}')
    const link = screen.getByRole('menuitem', { name: 'Export' })
    expect(document.activeElement).toBe(link)
    expect(link.getAttribute('aria-disabled')).toBe('true')
    const hash = window.location.hash
    await user.keyboard('{Enter}')
    await user.click(link)
    expect(window.location.hash).toBe(hash)
    expect(screen.getByRole('menu')).toBeTruthy()
  })

  it('preserves native link targets, downloads and modified clicks', async () => {
    const user = userEvent.setup()
    const trigger = renderMenu([
      { label: 'Open guest board', href: '#/board', target: '_blank' },
      { label: 'Download JSON', href: '/recipe.json', download: 'export.json' },
    ])
    await user.click(trigger)
    const link = screen.getByRole('menuitem', { name: 'Open guest board' })
    expect(link.tagName).toBe('A')
    expect(link.getAttribute('href')).toBe('#/board')
    expect(link.getAttribute('target')).toBe('_blank')
    const download = screen.getByRole('menuitem', { name: 'Download JSON' })
    expect(download.tagName).toBe('A')
    expect(download.getAttribute('download')).toBe('export.json')
    // Inspect the native click after React handlers run, then suppress jsdom navigation.
    let canceledByMenu: boolean | undefined
    document.addEventListener(
      'click',
      (event) => {
        canceledByMenu = event.defaultPrevented
        event.preventDefault()
      },
      { once: true }
    )
    fireEvent.click(link, { ctrlKey: true })
    expect(canceledByMenu).toBe(false)
  })

  it('activates a callback once and lets the destination take focus', async () => {
    const user = userEvent.setup()
    const open = vi.fn(() => screen.getByRole('button', { name: 'Next' }).focus())
    const trigger = renderMenu([{ label: 'Edit', onSelect: open }])
    trigger.focus()
    await user.keyboard('{Enter}{Enter}')
    expect(open).toHaveBeenCalledOnce()
    expect(screen.queryByRole('menu')).toBeNull()
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Next' }))
  })
})
