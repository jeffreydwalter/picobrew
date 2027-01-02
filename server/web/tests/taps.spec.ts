import { test, expect } from '@playwright/test'

test.beforeEach(async ({ request }) => {
  const response = await request.get('/api/v1/auth/session')
  expect((await response.json()).demo).toBe(true)
})

test('the number of taps can change without moving a keg', async ({ page }) => {
  async function setTaps(count: number) {
    await page.getByRole('button', { name: 'Tap settings' }).click()
    await page.getByLabel('Number of taps').fill(String(count))
    await page.getByRole('button', { name: 'Save', exact: true }).click()
  }
  await page.goto('/#/taps')
  const taps = page.getByRole('listitem', { name: /^Tap \d+$/ })
  await expect(taps).toHaveCount(3)
  const connected = await taps.nth(2).getByRole('heading').innerText()

  await setTaps(1)
  await expect(page.getByText('Take the keg off tap 3 first')).toBeVisible()
  await page.getByRole('button', { name: 'Cancel' }).click()

  await setTaps(24)
  await expect(taps).toHaveCount(24)
  await expect(taps.nth(2)).toContainText(connected)
  for (const width of [1440, 390]) {
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/#/board')
    await expect(page.getByRole('listitem', { name: 'Tap 24' })).toContainText('Empty')
    expect(
      await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)
    ).toBe(true)
  }

  await page.goto('/#/taps')
  await setTaps(3)
  await expect(taps).toHaveCount(3)
})

for (const width of [1440, 390]) {
  test(`a brew becomes a keg and reaches the guest board at ${width}px`, async ({ page }) => {
    const errors: string[] = []
    page.on('pageerror', (error) => errors.push(error.message))
    await page.setViewportSize({ width, height: 900 })
    const beer = `Test Porter ${width}`
    const fits = () =>
      page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)

    await page.goto('/#/history/demo-history-demo-z')
    await page.getByRole('button', { name: 'Fill a serving keg' }).click()
    await page.getByLabel('Beer', { exact: true }).fill(beer)
    await page.getByLabel('Status').selectOption('ready')
    await page.getByRole('button', { name: 'Save keg' }).click()
    await expect(page.getByRole('heading', { name: 'The tap list.' })).toBeVisible()
    await expect(page.getByRole('heading', { name: beer })).toBeVisible()
    expect(await fits()).toBe(true)
    await page.screenshot({ path: test.info().outputPath('taps.png'), fullPage: true })

    const tap = page.getByRole('listitem', { name: 'Tap 2' })
    await tap.getByRole('button', { name: 'Put on a keg' }).click()
    await expect(page.getByRole('button', { name: 'Put on tap' })).toBeDisabled()
    const next = page.getByLabel('Keg', { exact: true })
    await next.selectOption(
      (await next.locator('option', { hasText: beer }).getAttribute('value')) || ''
    )
    await expect(page.locator('.guest-preview')).toContainText(beer)
    await page.getByRole('button', { name: 'Put on tap' }).click()
    await expect(tap.getByRole('heading', { name: beer })).toBeVisible()

    await page.goto('/#/history/demo-history-demo-z')
    const filled = page.getByRole('region', { name: 'Serving kegs from this brew' })
    await expect(filled.getByRole('listitem').filter({ hasText: beer })).toContainText('On tap 2')
    expect(await fits()).toBe(true)
    await filled.screenshot({ path: test.info().outputPath('brew-kegs.png') })

    await page.goto('/#/board')
    const guestTap = page.getByRole('listitem', { name: 'Tap 2' })
    await expect(guestTap).toContainText(beer)
    await expect(page.getByText('SIMULATION', { exact: true })).toBeVisible()
    await expect(page.getByRole('navigation')).toHaveCount(0)
    expect(await fits()).toBe(true)
    await page.screenshot({ path: test.info().outputPath('board.png'), fullPage: true })

    await page.goto('/#/taps')
    await tap.getByRole('button', { name: 'Change keg' }).click()
    await page.getByRole('button', { name: 'Take off tap' }).click()
    await expect(tap.getByRole('heading', { name: 'Empty' })).toBeVisible()
    await page.getByText(/^Finished kegs/).click()
    await page.getByRole('button', { name: `Remove ${beer}` }).click()
    await page.getByRole('button', { name: 'Remove keg' }).click()
    await expect(page.getByRole('heading', { name: beer })).toHaveCount(0)
    expect(errors).toEqual([])
  })
}

test('the guest board does not poll the brewery', async ({ page }) => {
  await page.clock.install()
  const paths: string[] = []
  page.on('request', (request) => paths.push(new URL(request.url()).pathname))
  await page.goto('/#/board')
  await expect(page.getByRole('listitem', { name: 'Tap 1' })).toContainText('Studio Porter')
  paths.length = 0
  await page.clock.runFor(31000)
  await expect.poll(() => paths).toContain('/api/v1/tap-board')
  expect(paths.filter((path) => path.startsWith('/api/') && !path.endsWith('/tap-board'))).toEqual(
    []
  )
})

test('a description saved elsewhere survives an edit to the notes', async ({ page, context }) => {
  const edit = async (tab: typeof page) => {
    await tab.setViewportSize({ width: 390, height: 844 })
    await tab.goto('/#/taps')
    await tab.getByRole('button', { name: 'Edit Studio Porter' }).first().click()
  }
  const other = await context.newPage()
  await edit(page)
  await edit(other)
  await other.getByLabel('Description for guests').fill('Made with peanuts.')
  await other.getByRole('button', { name: 'Save keg' }).click()
  await expect(other.getByRole('dialog')).toHaveCount(0)

  await page.getByLabel('Private notes').fill('Second pour is better.')
  await page.getByRole('button', { name: 'Save keg' }).click()
  await expect(page.getByText(/changed while you were editing/)).toBeInViewport()
  await page.screenshot({ path: test.info().outputPath('conflict.png') })
  await page.getByRole('button', { name: 'Save keg' }).click()
  await expect(page.getByRole('dialog')).toHaveCount(0)

  await page.goto('/#/board')
  await expect(page.getByRole('listitem', { name: 'Tap 1' })).toContainText('Made with peanuts.')
})

for (const width of [1440, 390]) {
  test(`a design reaches the guest board after it is saved at ${width}px`, async ({ page }) => {
    const errors: string[] = []
    page.on('pageerror', (error) => errors.push(error.message))
    await page.setViewportSize({ width, height: 900 })
    const fits = () =>
      page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)
    const save = async (name: string) => {
      await page.goto('/#/taps')
      await page.getByRole('link', { name: 'Change board look' }).click()
      await page.getByRole('button', { name: new RegExp('^' + name) }).click()
      await page.getByRole('button', { name: 'Save look' }).click()
      await expect(page.getByText('Saved. Guests see this look.')).toBeVisible()
    }
    const canvas = page.locator('.board-canvas')
    for (const name of ['Chalkboard', 'Beer hall', 'Late shift']) {
      await save(name)
      expect(await fits()).toBe(true)
      await page.screenshot({ path: test.info().outputPath(`${name}.png`), fullPage: true })
      await page.goto('/#/board')
      await expect(canvas).toHaveAttribute('data-layout', /./)
      await expect(page.getByRole('listitem', { name: /^Tap \d+$/ })).toHaveCount(3)
      expect(await fits()).toBe(true)
      await page.screenshot({ path: test.info().outputPath(`${name} board.png`), fullPage: true })
    }
    // A wall screen shows every tap, and the picture has the same proportions.
    const places = (root: string, scale: number) =>
      page.locator(`${root} li, ${root} h2, ${root} .tap-number`).evaluateAll(
        (items, [root, scale]) => {
          const origin = document.querySelector(String(root))!.getBoundingClientRect()
          return items.map((item) => {
            const box = item.getBoundingClientRect()
            return [box.x - origin.x, box.y - origin.y, box.width, box.height].map((value) =>
              Math.round(value / Number(scale))
            )
          })
        },
        [root, scale] as const
      )
    await page.setViewportSize({ width: 1920, height: 1080 })
    await expect(page.getByRole('listitem', { name: 'Tap 3' })).toBeInViewport({ ratio: 1 })
    expect(await page.evaluate(() => document.documentElement.scrollHeight)).toBe(1080)
    const board = await places('.board-canvas', 1)
    await page.setViewportSize({ width, height: 900 })
    await page.goto('/#/taps/design')
    const picture = page.getByRole('img', { name: 'Your guest board on a wall screen' })
    const shown = (await picture.boundingBox())!
    const preview = await places('.board-preview .board-canvas', (shown.width - 2) / 1920)
    expect(preview).toHaveLength(board.length)
    preview.forEach((box, index) =>
      box.forEach((value, side) => expect(Math.abs(value - board[index][side])).toBeLessThan(6))
    )
    await save('Standard')
    await page.goto('/#/board')
    await expect(canvas).toBeVisible()
    await expect(canvas).not.toHaveAttribute('data-layout')
    expect(errors).toEqual([])
  })
}

test('an unsaved look is kept until the owner agrees to leave', async ({ page }) => {
  await page.setViewportSize({ width: 1440, height: 900 })
  await page.goto('/#/overview')
  await page.goto('/#/taps')
  await page.getByRole('link', { name: 'Change board look' }).click()
  await page.getByRole('button', { name: /^Chalkboard/ }).click()
  let asked = 0
  page.on('dialog', (dialog) => (++asked < 3 ? dialog.dismiss() : dialog.accept()))
  const unsaved = page.getByText('Not saved.')
  await page.getByRole('link', { name: 'Recipes' }).click()
  await expect.poll(() => asked).toBe(1)
  await expect(unsaved).toBeVisible()
  await page.evaluate(() => history.back())
  await expect.poll(() => asked).toBe(2)
  await expect(unsaved).toBeVisible()
  await page.evaluate(() => history.back())
  await expect.poll(() => asked).toBe(3)
  await expect(page).toHaveURL(/#\/taps$/)
})

test('controls stay reachable on a phone held sideways', async ({ page }) => {
  await page.setViewportSize({ width: 667, height: 375 })
  await page.goto('/#/taps/design')
  for (const control of [
    page.getByRole('button', { name: /^Standard/ }),
    page.getByRole('button', { name: /^Late shift/ }),
  ]) {
    await control.scrollIntoViewIfNeeded()
    await control.click({ trial: true, timeout: 5000 })
    const covered = await control.evaluate((item) => {
      const box = item.getBoundingClientRect()
      const top = document.elementFromPoint(box.x + 5, box.y + box.height / 2)
      return !item.contains(top)
    })
    expect(covered).toBe(false)
  }
})
