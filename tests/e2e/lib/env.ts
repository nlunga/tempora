// Addresses of the isolated end-to-end stack started by stack.sh.
import { execFileSync } from 'node:child_process'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

export const HTTP_PORT = Number(process.env.E2E_HTTP_PORT ?? 8188)
export const SMTP_PORT = Number(process.env.E2E_SMTP_PORT ?? 2625)
export const PREVIEW_PORT = Number(process.env.E2E_PREVIEW_PORT ?? 8189)
export const APP_ORIGIN = `http://localhost:${HTTP_PORT}`
export const PREVIEW_ORIGIN = `http://127.0.0.1:${PREVIEW_PORT}`
export const DOMAINS = ['alpha.e2e.test', 'beta.e2e.test']

export const ADMIN_USER = 'e2e-admin'
// Throwaway credential for the disposable test stack only; the stack's
// database is deleted by `stack.sh down`.
export const ADMIN_PASSWORD = 'e2e-only-password-not-secret'

const here = dirname(fileURLToPath(import.meta.url))

/** Runs the core API's operator CLI inside the test stack. */
export function apiCli(args: string[], input?: string): string {
  return execFileSync('sh', [join(here, '..', 'stack.sh'), 'exec', 'api', 'tempora-api', ...args], {
    input,
    encoding: 'utf8',
    stdio: ['pipe', 'pipe', 'pipe'],
  })
}

/** Runs a docker compose command against the test stack. */
export function stackCompose(args: string[]): string {
  return execFileSync('sh', [join(here, '..', 'stack.sh'), 'compose', ...args], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] })
}
