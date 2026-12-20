/// <reference types="vite/client" />

interface ImportMetaEnv {
  /** Contact address shown on the privacy, terms and abuse pages. */
  readonly VITE_TEMPORA_ABUSE_EMAIL?: string
}

// Generated at build time from the repository's docs/ (build/vite-plugin-docs.ts).
declare module 'virtual:tempora-docs' {
  /** Base URL of the documentation sources; append a page's file. */
  export const source: string
  export const nav: { title: string; slugs: string[] }[]
  export const pages: Record<string, { title: string; file: string; load: () => Promise<{ title: string; html: string }> }>
}
