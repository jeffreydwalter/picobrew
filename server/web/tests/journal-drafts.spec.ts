import { expect, test } from '@playwright/test'

test('a journal restores notes, rating and unfinished conditioning entries for their batch', async ({
  page,
  request,
}) => {
  test.slow()
  expect((await (await request.get('/api/v1/auth/session')).json()).demo).toBe(true)
  const id = 'demo-history-demo-pro'
  const journal = '/#/history/' + id
  const path = '/api/v1/brews/' + id
  const saved = await (await request.get(path)).json()
  const notes = 'Citrus peel at knockout ' + Date.now()
  const stage = 'Check carbonation ' + Date.now()
  const rating = saved.rating === 4 ? 3 : 4
  const dialogs: string[] = []
  page.on('dialog', async (dialog) => {
    dialogs.push(dialog.type())
    await dialog.dismiss()
  })
  const noteField = page.getByLabel('Brew notes', { exact: true })
  const ratingButton = page.getByRole('button', { name: 'Rate ' + rating + ' out of 5' })
  const stageField = page.getByLabel('Additional stage')

  await page.goto(journal)
  await noteField.fill(notes)
  await ratingButton.click()
  await stageField.fill(stage)
  await page.getByRole('button', { name: 'Back', exact: true }).press('Enter')
  await expect(page.getByRole('heading', { name: 'The session journal.' })).toBeVisible()
  await page.goto('/#/history/demo-history-demo-s')
  await expect(noteField).not.toHaveValue(notes)
  await expect(stageField).toHaveValue('')
  await page.goto(journal)
  await expect(noteField).toHaveValue(notes)
  await expect(stageField).toHaveValue(stage)
  await expect(ratingButton).toHaveAttribute('aria-pressed', 'true')
  await page.reload()
  await expect(noteField).toHaveValue(notes)
  await expect(stageField).toHaveValue(stage)
  const before = await (await request.get(path)).json()
  expect(before.notes).toBe(saved.notes)
  expect(before.rating).toBe(saved.rating)
  expect(before.conditioning).toEqual(saved.conditioning)
  expect(dialogs).toEqual([])

  // Failed writes retain both copies, including across a reload.
  await page.route('**' + path, (route) =>
    route.request().method() === 'PATCH'
      ? route.fulfill({ status: 503, json: { error: 'Unavailable' } })
      : route.continue()
  )
  const save = page.getByRole('button', { name: 'Save notes', exact: true })
  const failure = page.waitForResponse((r) => r.status() === 503 && r.url().endsWith(path))
  await save.click()
  await failure
  await page.unroute('**' + path)
  await page.reload()
  await expect(noteField).toHaveValue(notes)
  await expect(stageField).toHaveValue(stage)
  await save.click()
  await expect(save).toBeDisabled()
  await expect.poll(async () => (await (await request.get(path)).json()).notes).toBe(notes)
  await page.reload()
  await expect(noteField).toHaveValue(notes)
  await expect(save).toBeDisabled()
  await expect(stageField).toHaveValue(stage)
  await page.getByRole('button', { name: 'Add stage to brew' }).click()
  await expect(stageField).toHaveValue('')
  await expect(page.getByRole('row').filter({ hasText: stage })).toHaveCount(1)
  await page.reload()
  await expect(stageField).toHaveValue('')
  await expect(page.getByRole('row').filter({ hasText: stage })).toHaveCount(1)

  const when = page.getByLabel('Recorded at')
  await when.fill('2025-01-02T13:15')
  await stageField.fill('Another unrecorded stage')
  await page.reload()
  await expect(when).toHaveValue('2025-01-02T13:15')
  await expect(stageField).toHaveValue('Another unrecorded stage')
  // The operator can leave while a timestamp is being recorded.
  let finishRequest!: () => void
  const permitResponse = new Promise<void>((resolve) => (finishRequest = resolve))
  await page.route('**' + path + '/conditioning', async (route) => {
    const response = await route.fetch()
    await permitResponse
    await route.fulfill({ response })
  })
  const recorded = page.waitForResponse((r) => r.url().endsWith(path + '/conditioning'))
  await page.getByRole('button', { name: 'Start ' + stage, exact: true }).click()
  try {
    await page.getByRole('button', { name: 'Back', exact: true }).press('Enter')
    await expect(page.getByRole('heading', { name: 'The session journal.' })).toBeVisible()
  } finally {
    finishRequest()
  }
  expect((await recorded).ok()).toBe(true)
  await page.goto(journal)
  await expect(when).toHaveValue('')
  await expect(stageField).toHaveValue('Another unrecorded stage')
  await page.getByRole('button', { name: /discard draft/i }).click()
  await expect(stageField).toHaveValue('')
  await expect(page.getByRole('button', { name: 'Complete ' + stage, exact: true })).toBeVisible()
  expect(dialogs).toEqual([])
})
