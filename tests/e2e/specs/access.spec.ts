import { expect, test } from '@playwright/test'
import { inbox, openHome, unique } from '../lib/fixtures'
import { sendMail } from '../lib/smtp'

test('another browser cannot read, list or delete my mailbox', async ({ page, browser }) => {
  const address = await openHome(page)
  const subject = unique('Private')
  await sendMail({ to: address, subject, text: 'secret contents', attachments: [{ filename: 'a.txt', contentType: 'text/plain', content: 'secret file' }] })
  await expect(inbox(page).getByText(subject)).toBeVisible({ timeout: 30_000 })
  const mine = await (await page.request.get('/api/v1/addresses')).json()
  const box = mine.data.addresses.find((a: { address: string }) => a.address === address)
  const msgs = await (await page.request.get(`/api/v1/inbox/${box.id}`)).json()
  const msg = msgs.data.messages[0]
  const full = await (await page.request.get(`/api/v1/messages/${msg.id}`)).json()
  const att = full.data.attachments[0]

  // A stranger: separate browser context, so separate cookies.
  const other = await browser.newContext()
  const req = other.request
  const denied = [
    await req.get(`/api/v1/addresses/${box.id}`),
    await req.get(`/api/v1/inbox/${box.id}`),
    await req.get(`/api/v1/messages/${msg.id}`),
    await req.get(`/api/v1/attachments/${att.id}`),
    await req.delete(`/api/v1/messages/${msg.id}`, { headers: { 'X-Tempora-Request': '1' } }),
    await req.delete(`/api/v1/addresses/${box.id}`, { headers: { 'X-Tempora-Request': '1' } }),
    await req.post(`/api/v1/messages/${msg.id}/preview`, { headers: { 'X-Tempora-Request': '1' }, data: {} }),
  ]
  for (const r of denied) {
    expect([401, 403, 404], `${r.url()} → ${r.status()}`).toContain(r.status())
    expect(await r.text()).not.toContain('secret')
  }
  // The stranger's own address list does not include mine.
  const theirs = await (await req.get('/api/v1/addresses')).json()
  expect(JSON.stringify(theirs)).not.toContain(address)
  await other.close()

  // Mutations without the CSRF header are refused even with my cookies.
  const csrf = await page.request.delete(`/api/v1/messages/${msg.id}`)
  expect(csrf.status()).toBe(403)
  // And the message is still there.
  expect((await page.request.get(`/api/v1/messages/${msg.id}`)).status()).toBe(200)
})

test('invalid or forged mailbox credentials are refused', async ({ page, browser }) => {
  await openHome(page)
  const cookies = await page.context().cookies()
  const mailboxCookie = cookies.find((c) => c.httpOnly && c.value.length > 20)
  expect(mailboxCookie, 'mailbox cookie').toBeTruthy()
  expect(mailboxCookie!.sameSite).toBe('Strict')
  const forged = await browser.newContext()
  await forged.addCookies([{ ...mailboxCookie!, value: mailboxCookie!.value.slice(0, -4) + 'AAAA' }])
  const res = await forged.request.get('/api/v1/addresses')
  const body = await res.json()
  expect(body.data.addresses).toEqual([])
  await forged.close()
})
