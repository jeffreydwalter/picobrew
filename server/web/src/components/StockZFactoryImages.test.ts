// @vitest-environment jsdom
import { createElement } from 'react'
import { cleanup, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { StockZFactoryImages } from './StockZFactoryImages'
import { HubContext, type HubState } from '../context'
import { StockBrewerFleet } from './StockBrewerFleet'
import { StockSetupGuide } from './StockSetupGuide'

const path = '/api/v1/stock-z-firmware-images'
const older = {
  version: '0.0.116',
  file_name: 'zseries_0_0_116.bin',
  bytes: 1024,
  sha256: 'a'.repeat(64),
  saved: false,
}
const current = {
  version: '0.0.119',
  file_name: 'zseries_0_0_119.bin',
  bytes: 2048,
  sha256: 'b'.repeat(64),
  saved: true,
}
const fetchMock = vi.fn<typeof fetch>()
const originalShowModal = Object.getOwnPropertyDescriptor(HTMLDialogElement.prototype, 'showModal')

beforeEach(() => {
  vi.stubGlobal('fetch', fetchMock)
  Object.defineProperty(HTMLDialogElement.prototype, 'showModal', {
    configurable: true,
    value(this: HTMLDialogElement) {
      this.open = true
    },
  })
})

afterEach(() => {
  cleanup()
  fetchMock.mockReset()
  vi.unstubAllGlobals()
  if (originalShowModal)
    Object.defineProperty(HTMLDialogElement.prototype, 'showModal', originalShowModal)
  else Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal')
})

function serveImages(failFirstSave = false) {
  let saved = false
  let attempts = 0
  fetchMock.mockImplementation(async (url, options) => {
    const method = options?.method ?? 'GET'
    if (method === 'GET' && url === path)
      return Response.json({ images: [{ ...older, saved }, current] })
    if (method === 'PUT' && url === path + '/' + older.version) {
      attempts++
      if (failFirstSave && attempts === 1)
        return Response.json(
          { error: { message: 'Could not save the factory file.' } },
          { status: 502 }
        )
      saved = true
      return Response.json({ ...older, saved })
    }
    throw new Error(`Unexpected request: ${method} ${url}`)
  })
}

// Include every request so any attempted brewer API call fails the assertion.
function requests() {
  return fetchMock.mock.calls.map(([url, options]) => [
    options?.method ?? 'GET',
    url,
    options?.body,
  ])
}

async function expectDownload(image: typeof older) {
  const link = await screen.findByRole('link', { name: 'Download copy' })
  expect(link.getAttribute('href')).toBe(path + '/' + image.version + '/download')
  expect(link.getAttribute('download')).toBe(image.file_name)
}

it('opens the reported version and saves only the selected factory file on the Hub', async () => {
  serveImages()
  const user = userEvent.setup()
  render(createElement(StockZFactoryImages, { initialVersion: current.version, onClose: vi.fn() }))
  await screen.findByRole('dialog', { name: 'Z factory firmware files' })
  await expectDownload(current)
  const selector = screen.getByRole('combobox', { name: 'Factory version' }) as HTMLSelectElement
  expect(selector.value).toBe(current.version)
  expect(requests()).toEqual([['GET', path, undefined]])

  await user.selectOptions(selector, older.version)
  expect(screen.queryByRole('link', { name: 'Download copy' })).toBeNull()
  await user.click(screen.getByRole('button', { name: 'Save on Hub' }))
  await expectDownload(older)
  await user.selectOptions(selector, current.version)
  await expectDownload(current)
  expect(requests()).toEqual([
    ['GET', path, undefined],
    ['PUT', path + '/' + older.version, undefined],
  ])
})

it('keeps a failed save unavailable for download and lets the operator retry it', async () => {
  serveImages(true)
  const user = userEvent.setup()
  render(createElement(StockZFactoryImages, { initialVersion: older.version, onClose: vi.fn() }))
  const save = () => screen.findByRole('button', { name: 'Save on Hub' })
  await user.click(await save())
  expect((await screen.findByRole('alert')).textContent).toContain(
    'Could not save the factory file.'
  )
  expect(screen.queryByRole('link', { name: 'Download copy' })).toBeNull()

  await user.click(await save())
  await expectDownload(older)
  expect(screen.queryByRole('alert')).toBeNull()
  expect(requests()).toEqual([
    ['GET', path, undefined],
    ['PUT', path + '/' + older.version, undefined],
    ['PUT', path + '/' + older.version, undefined],
  ])
})

it('opens the archive from a direct Program Maker module without a factory check-in', async () => {
  serveImages()
  const fleet = {
    picos: [],
    zs: [{ id: 'kitchen', name: 'Kitchen Z', base_url: 'http://192.168.1.20' }],
    syncModules: [],
    loading: false,
    error: '',
  }
  render(
    createElement(
      HubContext.Provider,
      { value: {} as HubState },
      createElement(StockBrewerFleet, { fleet })
    )
  )
  await userEvent.setup().click(screen.getByRole('button', { name: 'Factory firmware files' }))
  await expectDownload(current)
  expect(requests()).toEqual([['GET', path, undefined]])
})

it('opens the archive from USB setup without connecting any hardware', async () => {
  serveImages()
  fetchMock.mockResolvedValueOnce(Response.json({ available: true, devices: [] }))
  render(
    createElement(
      HubContext.Provider,
      { value: {} as HubState },
      createElement(StockSetupGuide, { onClose: vi.fn() })
    )
  )
  await screen.findByText('No matching USB adapter detected.')
  await userEvent.setup().click(screen.getByRole('button', { name: 'Z factory firmware files' }))
  await screen.findByRole('combobox', { name: 'Factory version' })
  expect(requests()).toEqual([
    ['GET', '/api/v1/usb/devices', undefined],
    ['GET', path, undefined],
  ])
})
