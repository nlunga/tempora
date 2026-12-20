// Prepares the freshly started test stack: an administrator account and
// short mailbox lifetimes so expiry can be observed within a test run.
import { ADMIN_PASSWORD, ADMIN_USER, apiCli } from './lib/env'

export default function globalSetup() {
  apiCli(['mailboxes', 'settings', '--lifetime=5m', '--max-lifetime=10m', '--max-per-client=20'])
  try {
    apiCli(['admin', 'users', 'remove', ADMIN_USER])
  } catch {
    // not present yet
  }
  apiCli(['admin', 'users', 'add', ADMIN_USER, '--role=admin', '--password-stdin'], `${ADMIN_PASSWORD}\n`)
}
