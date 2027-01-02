import { expect, test } from '@playwright/test'

test('recovers profile and firmware edits across navigation and reload and commits only on Save', async ({
  page,
}) => {
  const profiles = ['first', 'second'].map((id, index) => ({
    id,
    name: id,
    batch_liters: index + 4,
    efficiency: 65,
    max_grain_kg: 2,
    max_hop_slot_g: 4,
    notes: '',
  }))
  let source = { repository: 'test-owner/brew', ref: 'main' }
  const writes: string[] = []
  const dialogs: string[] = []
  page.on('dialog', async (dialog) => {
    dialogs.push(dialog.message())
    await dialog.dismiss()
  })
  await page.route('**/api/v1/profiles', (route) => route.fulfill({ json: profiles }))
  await page.route('**/api/v1/profiles/first', async (route) => {
    writes.push(route.request().method())
    Object.assign(profiles[0], route.request().postDataJSON())
    await route.fulfill({ json: profiles[0] })
  })
  await page.route('**/api/v1/firmware/settings', async (route) => {
    if (route.request().method() === 'PUT') {
      writes.push('PUT')
      source = route.request().postDataJSON()
    }
    await route.fulfill({ json: source })
  })

  await page.goto('/#/settings')
  const model = page.getByLabel('Equipment model')
  const volume = page.getByLabel('Usable batch size (L)')
  await expect(volume).toHaveValue('4', { timeout: 20000 })
  await volume.fill('7.5')
  await model.selectOption('second')
  await expect(volume).toHaveValue('5')
  await volume.fill('6.25')
  await model.selectOption('first')
  await expect(volume).toHaveValue('7.5')

  await volume.fill('7.6')

  const repository = page.getByLabel('GitHub repository')
  const ref = page.getByLabel('Branch or tag')
  await repository.fill('https://test-owner:private-pass@github.com/org/repo?token=private-token')
  await ref.fill('release/candidate')
  await expect(page.getByText(/Re-enter other values/)).toBeVisible()
  const stored = await page.evaluate(() => JSON.stringify([localStorage, sessionStorage]))
  expect(stored).not.toContain('private-pass')
  expect(stored).not.toContain('private-token')
  await page.getByRole('link', { name: 'API explorer', exact: true }).click()
  await expect(page.getByRole('heading', { name: 'Explore the hub API.' })).toBeVisible()
  await page.goBack()
  await expect(volume).toHaveValue('7.6')
  await expect(ref).toHaveValue('release/candidate')
  await expect(repository).toHaveValue('')
  await repository.fill('https://github.com/test-owner/firmware')
  await page.reload()
  await expect(repository).toHaveValue('https://github.com/test-owner/firmware')
  await expect(ref).toHaveValue('release/candidate')
  await expect(volume).toHaveValue('7.6')
  expect(writes).toEqual([])

  await page.getByRole('button', { name: 'Save calibration' }).click()
  await expect(page.getByText('Equipment calibration saved.')).toBeVisible()
  await page.getByRole('button', { name: 'Save source' }).click()
  await expect(page.getByText('Firmware source saved.')).toBeVisible()
  await page.reload()
  await expect(repository).toHaveValue(source.repository)
  await expect(model).toHaveValue('second')
  await expect(volume).toHaveValue('6.25')
  await page.getByRole('button', { name: /discard draft/i }).click()
  await expect(volume).toHaveValue('5')
  await model.selectOption('first')
  await expect(volume).toHaveValue('7.6')
  await expect(page.getByRole('button', { name: /discard draft/i })).toHaveCount(0)
  expect(writes).toEqual(['PUT', 'PUT'])
  expect(dialogs).toEqual([])
})
