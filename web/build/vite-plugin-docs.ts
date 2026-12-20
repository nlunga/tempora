// Serves the rendered documentation as virtual modules:
//
//   virtual:tempora-docs              navigation, titles and a loader per page
//   virtual:tempora-docs/page/<slug>  one page: { title, html }, its own chunk
//
// Images and diagrams are imported, so Vite fingerprints them like any
// other asset (served from /assets/ with immutable caching).

import path from 'node:path'
import { searchForWorkspaceRoot, type Plugin, type ViteDevServer } from 'vite'
import { renderDocs, SOURCE_REF, SOURCE_URL, type DocSet } from './docs.ts'

const INDEX = 'virtual:tempora-docs'
const PAGE = `${INDEX}/page/`

export function docsPlugin(root: string): Plugin {
  let cache: DocSet | null = null
  const checkSourceLinks = process.env.TEMPORA_DOCS_CHECK_SOURCE_LINKS !== 'false'
  const docs = () => {
    try {
      return (cache ??= renderDocs(root, { checkSourceLinks }))
    } catch (err) {
      // The bundler's error output can drop all but the first line.
      console.error(String(err instanceof Error ? err.message : err))
      throw err
    }
  }
  const docsDir = path.join(root, 'docs')
  const changelog = path.join(root, 'CHANGELOG.md')

  return {
    name: 'tempora-docs',
    config(_, env) {
      if (env.command !== 'serve') return
      // In development the images are served from outside web/.
      return { server: { fs: { allow: [searchForWorkspaceRoot(process.cwd()), docsDir] } } }
    },
    resolveId(id) {
      if (id === INDEX || id.startsWith(PAGE)) return `\0${id}`
    },
    load(id) {
      if (id === `\0${INDEX}`) {
        const { pages, nav } = docs()
        const entries = [...pages.values()].map(
          (p) =>
            `  ${JSON.stringify(p.slug)}: { title: ${JSON.stringify(p.title)}, file: ${JSON.stringify(p.file)}, load: () => import(${JSON.stringify(PAGE + p.slug)}) },`,
        )
        return (
          `export const source = ${JSON.stringify(`${SOURCE_URL}/blob/${SOURCE_REF}/`)};\n` +
          `export const nav = ${JSON.stringify(nav)};\nexport const pages = {\n${entries.join('\n')}\n};\n`
        )
      }
      if (id.startsWith(`\0${PAGE}`)) {
        const page = docs().pages.get(id.slice(PAGE.length + 1))
        if (!page) return null
        const imports = page.assets.map((a, i) => `import a${i} from ${JSON.stringify(a)};`)
        const parts = page.html.flatMap((h, i) => (i < page.assets.length ? [JSON.stringify(h), `a${i}`] : [JSON.stringify(h)]))
        return `${imports.join('\n')}\nexport const title = ${JSON.stringify(page.title)};\nexport const html = [${parts.join(', ')}].join('');\n`
      }
    },
    configureServer(server: ViteDevServer) {
      server.watcher.add([docsDir, changelog])
      const reload = (file: string) => {
        if (!file.startsWith(docsDir) && file !== changelog) return
        cache = null
        for (const m of server.moduleGraph.idToModuleMap.values()) {
          if (m.id?.startsWith(`\0${INDEX}`)) server.moduleGraph.invalidateModule(m)
        }
        server.ws.send({ type: 'full-reload' })
      }
      server.watcher.on('change', reload).on('add', reload).on('unlink', reload)
    },
  }
}
