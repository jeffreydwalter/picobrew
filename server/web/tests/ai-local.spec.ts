import { createServer } from 'node:http'
import type { AddressInfo } from 'node:net'
import { test, expect } from '@playwright/test'

// The fixture shares loopback with the test-owned Hub and changes its saved local endpoint.
test.skip(
  Boolean(process.env.HUB_TEST_URL),
  'Local model setup requires the disposable Hub started by this suite.'
)

for (const viewport of [
  { name: 'desktop', width: 1280, height: 900 },
  { name: 'mobile', width: 390, height: 844 },
]) {
  test(`a local model server drafts a recipe without a key on ${viewport.name}`, async ({
    page,
    request,
  }) => {
    expect((await (await request.get('/api/v1/auth/session')).json()).demo).toBe(true)
    const keys: (string | undefined)[] = []
    const server = createServer((incoming, response) => {
      keys.push(incoming.headers.authorization)
      response.setHeader('Content-Type', 'application/json')
      if (incoming.url === '/v1/models')
        return response.end(JSON.stringify({ object: 'list', data: [{ id: 'small:4b' }] }))
      response.end(
        JSON.stringify({
          choices: [
            {
              finish_reason: 'stop',
              message: {
                content: JSON.stringify({
                  text: 'A simple pale ale from your own server.',
                  needs_water_input: false,
                  starting_water: {
                    basis: 'catalog',
                    absorption_l_per_kg: null,
                    equipment_loss_l: null,
                    source_quote: null,
                  },
                  recipe: {
                    name: 'Local pale ale',
                    style: 'Pale ale',
                    description: 'A simple pale ale.',
                    source_model: null,
                    boil_liters: null,
                    source_yeast: 'Ale yeast',
                    tags: [],
                    notes: '',
                    batch_liters: 9.4635,
                    efficiency: 70,
                    ingredients: [
                      {
                        name: 'Starting keg water',
                        kind: 'water',
                        amount: 12.1,
                        unit: 'L',
                        use: 'starting keg',
                        minutes: 0,
                      },
                      { name: 'Pale malt', kind: 'fermentable', use: null, amount: 2, unit: 'kg' },
                      {
                        name: 'Cascade',
                        kind: 'hop',
                        amount: 20,
                        unit: 'g',
                        use: 'boil',
                        minutes: 60,
                        alpha: 5.5,
                      },
                      { name: 'Ale yeast', kind: 'yeast', use: null, amount: 1, unit: 'count' },
                    ],
                    steps: [
                      { name: 'Mash', kind: 'mash', target_c: 66, minutes: 60 },
                      { name: 'Boil', kind: 'boil', target_c: 97, minutes: 60 },
                    ],
                  },
                }),
              },
            },
          ],
        })
      )
    })
    await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve))
    const address = `http://127.0.0.1:${(server.address() as AddressInfo).port}`
    const headers = { 'X-CSRF-Token': 'demo' }
    try {
      await page.setViewportSize(viewport)
      await page.goto('/#/settings')
      await page.getByLabel('Provider', { exact: true }).selectOption('local')
      const timeout = page.getByLabel('Answer timeout (seconds)')
      await expect(timeout).toHaveValue('120')
      await timeout.fill('155')
      await page.getByLabel('Server address').fill(address)
      await page.getByRole('button', { name: 'Connect and load models' }).click()
      await expect(page.getByText('Connected. 1 model available.')).toBeVisible()
      const model = page.getByRole('combobox', { name: 'Model', exact: true })
      await model.click()
      const installed = page.getByRole('option', { name: 'small:4b' })
      await expect(installed).toBeVisible()
      if (viewport.name === 'desktop') {
        await model.press('ArrowDown')
        await model.press('Enter')
      } else {
        await installed.click()
      }
      await expect(model).toHaveValue('small:4b')
      const selected = viewport.name === 'mobile' ? 'custom:latest' : 'small:4b'
      if (viewport.name === 'mobile') await model.fill(selected)
      await page.getByLabel('Enable the brew assistant').check()
      expect(
        await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)
      ).toBe(true)
      await page.screenshot({
        path: test.info().outputPath(`local-server-${viewport.name}.png`),
        fullPage: true,
      })
      await page.getByRole('button', { name: 'Save assistant settings' }).click()
      await expect(page.getByLabel('Server address')).toHaveValue(`${address}/v1`)
      await page.reload()
      await expect(page.getByLabel('Server address')).toHaveValue(`${address}/v1`)
      await expect(model).toHaveValue(selected)
      await model.click()
      await expect(installed).toBeVisible()
      await model.press('Escape')
      await expect(timeout).toHaveValue('155')

      // The draft leaves out fields that the editor reads.
      await page.goto('/#/recipes/create-with-ai')
      await page.getByLabel('What would you like to explore?').fill('Draft a simple pale ale.')
      await page.getByRole('button', { name: 'Ask the assistant' }).click()
      await page.getByRole('button', { name: 'Review in recipe editor' }).click()
      await expect(page.getByLabel('Recipe name')).toHaveValue('Local pale ale')
      await expect(page.locator('main')).toContainText('120 min')
      const waterRow = page.locator('.plan-row').filter({
        has: page.locator('input[value="Starting keg water"]'),
      })
      await expect(waterRow.getByLabel('Amount (L)', { exact: true })).toHaveValue('12.1')
      await expect(page.locator('main')).not.toContainText('NaN')
      expect(keys.every((key) => key === undefined)).toBe(true)
    } finally {
      await request.put('/api/v1/ai/settings', { headers, data: { provider: 'local' } })
      await request.put('/api/v1/ai/settings', { headers, data: { provider: 'openai' } })
      server.close()
    }
  })
}
