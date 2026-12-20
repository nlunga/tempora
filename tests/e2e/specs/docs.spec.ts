import { expect, test, type Page } from '@playwright/test'

// The /docs pages are the repository's docs/, rendered at build time.

/** Every image in the article has loaded and decoded (none broken). */
async function expectImagesLoaded(page: Page) {
  const sizes = await page.locator('article img').evaluateAll(async (imgs) => {
    for (const img of imgs as HTMLImageElement[]) {
      img.loading = 'eager'
      await img.decode().catch(() => {})
    }
    return (imgs as HTMLImageElement[]).map((i) => i.naturalWidth)
  })
  expect(sizes.length).toBeGreaterThan(0)
  expect(sizes.filter((w) => w === 0)).toEqual([])
}

test('documentation: index, navigation, screenshots, diagrams and anchors', async ({ page }) => {
  const errors: string[] = []
  page.on('console', (m) => m.type() === 'error' && errors.push(m.text()))
  page.on('pageerror', (e) => errors.push(String(e)))

  await page.goto('/')
  await page.getByRole('banner').getByRole('link', { name: 'Docs' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Tempora documentation' })).toBeVisible()
  await expect(page).toHaveTitle('Tempora documentation — Tempora')

  const nav = page.getByRole('navigation', { name: 'Documentation' })
  await nav.getByRole('link', { name: 'User manual' }).click()
  await expect(page).toHaveURL(/\/docs\/user-manual$/)
  await expect(page.getByRole('heading', { level: 1, name: 'User manual' })).toBeVisible()
  await expect(nav.getByRole('link', { name: 'User manual' })).toHaveAttribute('aria-current', 'page')
  await expectImagesLoaded(page)

  // Links between documents navigate inside the app (no reload).
  await page.goto('/docs')
  await page.evaluate(() => ((window as unknown as { marker: number }).marker = 1))
  await page.locator('article').getByRole('link', { name: 'DEPLOYMENT.md' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Deployment guide' })).toBeVisible()
  expect(await page.evaluate(() => (window as unknown as { marker?: number }).marker)).toBe(1)

  await page.goto('/docs/diagrams/overall-architecture')
  await expect(page.getByRole('img', { name: 'Diagram: Overall architecture' })).toBeVisible()
  await expectImagesLoaded(page)

  // A deep link to a section scrolls it into view.
  await page.goto('/docs/deployment#10-reverse-proxy')
  await expect(page.locator('[id="10-reverse-proxy"]')).toBeInViewport()

  await page.goto('/docs/no-such-page')
  await expect(page.getByRole('heading', { name: 'Page not found' })).toBeVisible()

  expect(errors).toEqual([])
})
