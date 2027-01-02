import { expect, test } from '@playwright/test'

test('recovers the installed program after reload without writing to the machine', async ({
  page,
  request,
}) => {
  expect((await (await request.get('/api/v1/auth/session')).json()).demo).toBe(true)
  // The demo Pro starts an active brew. The demo S is idle and permits editing.
  const device = (await (await request.get('/api/v1/devices')).json()).find(
    (item: { id: string }) => item.id === 'demo-s'
  )
  expect(device).toMatchObject({
    adapter: 'simulator',
    online: true,
    status: { ready: true, busy: false, stopped: false },
  })
  const path = `/api/v1/devices/${device.id}/recipes`
  const { recipes } = await (await request.get(path)).json()
  const original = recipes[0]
  expect(original).toBeTruthy()
  const machineWrites: string[] = []
  page.on('request', (req) => {
    if (
      new URL(req.url()).pathname.startsWith(`/api/v1/devices/${device.id}/`) &&
      req.method() !== 'GET'
    )
      machineWrites.push(req.method() + ' ' + new URL(req.url()).pathname)
  })
  const dialogs: string[] = []
  page.on('dialog', async (dialog) => {
    dialogs.push(dialog.message())
    await dialog.dismiss()
  })
  await page.goto(`/#/devices/${device.id}?recipe=${encodeURIComponent(original.id)}`)
  const open = page.getByRole('button', { name: 'Edit saved program', exact: true })
  const editor = page.getByRole('dialog', { name: 'Edit the machine’s saved program' })
  const name = editor.getByLabel('Saved program name', { exact: true })
  await open.click()
  await name.fill('Unfinished porter')
  await page.reload()
  await open.click()
  await expect(name).toHaveValue('Unfinished porter')
  await editor.getByRole('button', { name: 'Discard draft' }).click()
  await expect(name).toHaveValue(original.name)
  await editor.getByRole('button', { name: 'Close', exact: true }).click()
  expect(machineWrites).toEqual([])
  expect(dialogs).toEqual([])
  expect((await (await request.get(path)).json()).recipes).toContainEqual(original)
})
