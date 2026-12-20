// Configuration for capturing documentation screenshots (docs/capture.sh).
import { defineConfig, devices } from '@playwright/test'
import { APP_ORIGIN } from '../lib/env'

export default defineConfig({
  testDir: '.',
  globalSetup: '../global-setup.ts',
  workers: 1,
  retries: 0,
  reporter: [['list']],
  outputDir: '../test-results/docs',
  use: {
    ...devices['Desktop Chrome'],
    baseURL: APP_ORIGIN,
    viewport: { width: 1280, height: 900 },
    colorScheme: 'light',
    locale: 'en-US',
    permissions: ['clipboard-read', 'clipboard-write'],
  },
})
