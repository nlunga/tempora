/// <reference types="vitest/config" />
import path from 'node:path'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'
import { docsPlugin } from './build/vite-plugin-docs.ts'

// The frontend only ever talks to the core backend through /api.
// In development Vite proxies /api to a locally running tempora-api; in
// production Caddy serves the built assets and proxies /api.
// docsPlugin renders the repository's docs/ for the /docs pages.
export default defineConfig({
  plugins: [react(), tailwindcss(), docsPlugin(path.resolve(import.meta.dirname, '..'))],
  server: {
    port: 5173,
    proxy: {
      '/api': { target: 'http://127.0.0.1:8080', changeOrigin: false },
    },
  },
  build: {
    target: 'es2022',
    sourcemap: false,
  },
  test: {
    environment: 'node',
    include: ['src/**/*.test.{ts,tsx}', 'build/**/*.test.ts'],
  },
})
