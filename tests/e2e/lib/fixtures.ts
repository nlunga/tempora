import { expect, type Page } from '@playwright/test'

/** Opens the home page and returns the address it generated. */
export async function openHome(page: Page): Promise<string> {
  await page.goto('/')
  const card = page.getByRole('region', { name: 'Your temporary address' })
  await expect(card).toBeVisible()
  const address = card.locator('p.font-mono').first()
  await expect(address).toHaveText(/^[a-z0-9.\-]+@[a-z0-9.\-]+$/)
  return (await address.textContent())!.trim()
}

export function inbox(page: Page) {
  return page.getByRole('list', { name: 'Messages' })
}

export function unique(prefix: string): string {
  return `${prefix} ${Date.now().toString(36)}${Math.random().toString(36).slice(2, 6)}`
}
