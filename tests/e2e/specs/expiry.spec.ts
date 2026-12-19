import { expect, test } from '@playwright/test'
import { inbox, openHome, unique } from '../lib/fixtures'
import { sendMail } from '../lib/smtp'

// The test stack sets a 5-minute mailbox lifetime (global-setup.ts), the
// shortest the server allows, so this test waits in real time.
test('address expires on time and its data is no longer accessible', async ({ page }) => {
  test.setTimeout(8 * 60_000)
  const address = await openHome(page)
  const subject = unique('Before expiry')
  await sendMail({ to: address, subject, text: 'expires soon' })
  await expect(inbox(page).getByText(subject)).toBeVisible({ timeout: 30_000 })
  const list = await (await page.request.get('/api/v1/addresses')).json()
  const box = list.data.addresses.find((a: { address: string }) => a.address === address)
  const msgs = await (await page.request.get(`/api/v1/inbox/${box.id}`)).json()
  const msgId = msgs.data.messages[0].id
  const left = new Date(box.expires_at).getTime() - Date.now()
  expect(left).toBeGreaterThan(4 * 60_000)
  expect(left).toBeLessThanOrEqual(5 * 60_000 + 5_000)

  // The page notices expiry by itself.
  await expect(page.getByText('Your address has expired')).toBeVisible({ timeout: left + 60_000 })
  await expect(page.getByText(address)).toBeVisible()

  // Expired access is denied through the API too.
  for (const path of [`/api/v1/addresses/${box.id}`, `/api/v1/inbox/${box.id}`, `/api/v1/messages/${msgId}`]) {
    const r = await page.request.get(path)
    expect([401, 403, 404, 410], `${path} → ${r.status()}`).toContain(r.status())
  }
  // Mail to the expired address is now refused at SMTP time.
  await expect(sendMail({ to: address, subject: 'too late', text: 'x' })).rejects.toThrow(/5\d\d/)

  // A new address can be generated straight away.
  await page.getByRole('button', { name: 'Get a new address' }).click()
  await expect(page.getByRole('region', { name: 'Your temporary address' }).locator('p.font-mono').first()).not.toHaveText(address)
})
