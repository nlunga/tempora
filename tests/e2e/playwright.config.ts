import { defineConfig, devices } from '@playwright/test'
import { APP_ORIGIN } from './lib/env'

export default defineConfig({
  testDir: './specs',
  globalSetup: './global-setup.ts',
  timeout: 60_000,
  expect: { timeout: 15_000 },
  fullyParallel: true,
  workers: process.env.CI ? 2 : 4,
  retries: 0,
  reporter: [
    ['list'],
    ['html', { open: 'never', outputFolder: 'playwright-report' }],
    ['json', { outputFile: 'test-results/results.json' }],
    // In CI, each failure also becomes an annotation on the commit.
    ...(process.env.CI ? [['github'] as ['github']] : []),
  ],
  use: {
    baseURL: APP_ORIGIN,
    trace: 'retain-on-failure',
    screenshot: 'only-on-failure',
  },
  projects: [
    { name: 'desktop', use: { ...devices['Desktop Chrome'] }, testIgnore: [/mobile\.spec/, /serial\.spec/] },
    { name: 'mobile', use: { ...devices['Pixel 7'] }, testMatch: /mobile\.spec/ },
    // Changes shared state (disables a domain, exhausts the rate limit), so
    // it runs alone after everything else.
    { name: 'serial', use: { ...devices['Desktop Chrome'] }, testMatch: /serial\.spec/, dependencies: ['desktop', 'mobile'], fullyParallel: false },
  ],
})
