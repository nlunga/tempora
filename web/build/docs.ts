// Build-time rendering of the repository documentation (docs/*.md,
// docs/diagrams/*.md and CHANGELOG.md) for the in-app /docs pages.
//
// The Markdown is converted to HTML here, in Node, so the browser bundle
// carries no Markdown parser. Mermaid diagrams cannot be drawn in the
// browser under the site's CSP (no inline styles), so each one is
// pre-rendered to an SVG named after a hash of its source
// (docs/diagrams/rendered/<hash>.svg, see render-diagrams.ts). A diagram
// edited without re-rendering, a broken link or a missing anchor fails the
// build.

import { createHash } from 'node:crypto'
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import path from 'node:path'
import GithubSlugger from 'github-slugger'
import { Marked, type Tokens } from 'marked'

/** Where links to repository files that are not documents point. */
export const SOURCE_URL = 'https://github.com/nlunga/tempora'
export const SOURCE_REF = 'develop'
export const RENDERED_DIR = 'docs/diagrams/rendered'

export type DocPage = {
  slug: string
  title: string
  file: string // repository-relative path of the Markdown source
  /** HTML split around assets: html[0] asset[0] html[1] asset[1] ... */
  html: string[]
  assets: string[] // absolute paths of images and diagrams
}

export type NavGroup = { title: string; slugs: string[] }

export type DocSet = { pages: Map<string, DocPage>; nav: NavGroup[] }

export type Diagram = { file: string; source: string; hash: string }

const ASSET = '\u0000asset\u0000'
const PRIVATE_IPV4 = /\b(?:10\.\d{1,3}|172\.(?:1[6-9]|2\d|3[01])|192\.168)\.\d{1,3}\.\d{1,3}\b/
const IMAGE = /\.(png|jpe?g|gif|svg|webp)$/i

/** Repository-relative paths of the Markdown files that become pages. */
export function docFiles(root: string): string[] {
  const md = (dir: string) =>
    readdirSync(path.join(root, dir))
      .filter((f) => f.endsWith('.md'))
      .sort()
      .map((f) => `${dir}/${f}`)
  return [...md('docs'), ...md('docs/diagrams'), 'CHANGELOG.md']
}

/** docs/ENVIRONMENT_VARIABLES.md -> environment-variables, docs/README.md -> "" */
export function slugFor(file: string): string {
  if (file === 'CHANGELOG.md') return 'changelog'
  const rel = file.replace(/^docs\//, '').replace(/\.md$/, '')
  return rel
    .replace(/(^|\/)README$/, '')
    .toLowerCase()
    .replace(/_/g, '-')
}

export function diagramHash(source: string): string {
  return createHash('sha256').update(source.trim()).digest('hex').slice(0, 16)
}

export function diagramPath(root: string, source: string): string {
  return path.join(root, RENDERED_DIR, `${diagramHash(source)}.svg`)
}

/** Every Mermaid block in the documentation, for the render script. */
export function findDiagrams(root: string): Diagram[] {
  const out: Diagram[] = []
  const marked = new Marked()
  for (const file of docFiles(root)) {
    marked.walkTokens(marked.lexer(readFileSync(path.join(root, file), 'utf8')), (t) => {
      if (t.type === 'code' && (t as Tokens.Code).lang === 'mermaid') {
        const source = (t as Tokens.Code).text
        out.push({ file, source, hash: diagramHash(source) })
      }
    })
  }
  return out
}

/**
 * Intrinsic size of a PNG or a mermaid-cli SVG, written into <img> so the
 * page does not shift as images load (attributes, not inline styles,
 * which the CSP forbids).
 */
export function imageSize(abs: string): { width: number; height: number } | null {
  const buf = readFileSync(abs)
  if (abs.endsWith('.png') && buf.toString('ascii', 12, 16) === 'IHDR') {
    return { width: buf.readUInt32BE(16), height: buf.readUInt32BE(20) }
  }
  if (abs.endsWith('.svg')) {
    const head = buf.toString('utf8', 0, 2000)
    const vb = /viewBox="[-\d.]+ [-\d.]+ ([\d.]+) ([\d.]+)"/.exec(head)
    if (vb) return { width: Math.round(Number(vb[1])), height: Math.round(Number(vb[2])) }
  }
  return null
}

function sizeAttrs(abs: string, scale = 1): string {
  const s = imageSize(abs)
  return s ? ` width="${Math.round(s.width * scale)}" height="${Math.round(s.height * scale)}"` : ''
}

// mermaid-cli draws 16px labels; at 80% they match the code blocks and
// diagrams up to ~1000px fit the column without scrolling.
const DIAGRAM_SCALE = 0.8

function escapeHtml(s: string): string {
  return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
}

function textOf(html: string): string {
  return html
    .replace(/<[^>]+>/g, '')
    .replace(/&lt;/g, '<')
    .replace(/&gt;/g, '>')
    .replace(/&quot;/g, '"')
    .replace(/&#39;/g, "'")
    .replace(/&amp;/g, '&')
}

type Pending = { from: string; slug: string; hash: string }

export type RenderOptions = {
  /**
   * Check that linked repository files outside docs/ exist. Off only in
   * the container build, which has docs/ but not the rest of the
   * repository; CI and local builds check them.
   */
  checkSourceLinks?: boolean
}

/**
 * Renders every document. Throws on a broken link, a missing anchor, a
 * missing image or a diagram whose SVG has not been rendered.
 */
export function renderDocs(root: string, { checkSourceLinks = true }: RenderOptions = {}): DocSet {
  const files = docFiles(root)
  const slugOf = new Map(files.map((f) => [f, slugFor(f)]))
  const pages = new Map<string, DocPage>()
  const ids = new Map<string, Set<string>>()
  const errors: string[] = []
  const pending: Pending[] = []

  for (const file of files) {
    const dir = path.posix.dirname(file)
    const slugger = new GithubSlugger()
    const pageIds = new Set<string>()
    const assets: string[] = []
    let title = ''
    let lastHeading = ''

    const asset = (abs: string) => {
      assets.push(abs)
      return ASSET
    }

    // Resolves a relative link from this document: another document, an
    // image, or any other repository file (linked on the source host).
    const resolve = (href: string): string | null => {
      if (/^[a-z][a-z0-9+.-]*:/i.test(href) || href.startsWith('//') || href.startsWith('#')) return href
      const [target, hash] = href.split('#', 2)
      const rel = path.posix.normalize(path.posix.join(dir, decodeURI(target)))
      const abs = path.join(root, rel)
      const exists = !rel.startsWith('..') && existsSync(abs)
      const inDocs = rel.startsWith('docs/') && !rel.startsWith('docs/test-evidence/')
      if (!exists && (inDocs || checkSourceLinks)) {
        errors.push(`${file}: link to missing file ${href}`)
        return null
      }
      const isDir = exists ? statSync(abs).isDirectory() : target.endsWith('/')
      const doc = isDir ? `${rel.replace(/\/$/, '')}/README.md` : rel
      if (slugOf.has(doc)) {
        const slug = slugOf.get(doc)!
        if (hash) pending.push({ from: file, slug, hash })
        return `/docs${slug ? `/${slug}` : ''}${hash ? `#${hash}` : ''}`
      }
      return `${SOURCE_URL}/${isDir ? 'tree' : 'blob'}/${SOURCE_REF}/${rel.replace(/\/$/, '')}`
    }

    const marked = new Marked({ gfm: true })
    marked.use({
      renderer: {
        heading({ tokens, depth }) {
          const inner = this.parser.parseInline(tokens)
          const text = textOf(inner)
          if (depth === 1 && !title) {
            title = text
            return '' // shown as the page title by the app
          }
          const id = slugger.slug(text)
          pageIds.add(id)
          lastHeading = text
          return `<h${depth} id="${id}">${inner}</h${depth}>\n`
        },
        link({ href, title: t, tokens }) {
          const inner = this.parser.parseInline(tokens)
          const to = resolve(href)
          if (to === null) return inner
          const external = /^https?:/i.test(to)
          return `<a href="${escapeHtml(to)}"${t ? ` title="${escapeHtml(t)}"` : ''}${external ? ' rel="noopener noreferrer"' : ''}>${inner}</a>`
        },
        image({ href, text }) {
          if (/^[a-z]+:/i.test(href)) {
            errors.push(`${file}: remote image ${href} (the CSP allows only local images)`)
            return ''
          }
          const abs = path.join(root, dir, decodeURI(href))
          if (!IMAGE.test(href) || !existsSync(abs)) {
            errors.push(`${file}: missing image ${href}`)
            return ''
          }
          return `<img src="${asset(abs)}" alt="${escapeHtml(text)}"${sizeAttrs(abs)} loading="lazy">`
        },
        code({ text, lang }) {
          if (lang !== 'mermaid') return false
          const svg = diagramPath(root, text)
          if (!existsSync(svg)) {
            errors.push(
              `${file}: diagram after "${lastHeading || title}" is not rendered (${path.basename(svg)}); run: npm run docs:diagrams`,
            )
            return ''
          }
          const label = lastHeading || title
          return (
            // Fixed scale, scrolling sideways when wider than the page:
            // shrunk to fit, the labels of the wide diagrams are unreadable.
            `<figure class="doc-diagram"><div class="doc-diagram-scroll" tabindex="0" role="group" aria-label="Diagram: ${escapeHtml(label)}"><img src="${asset(svg)}" alt="Diagram: ${escapeHtml(label)}"${sizeAttrs(svg, DIAGRAM_SCALE)} loading="lazy"></div>` +
            `<details><summary>Diagram source (Mermaid)</summary><pre><code>${escapeHtml(text)}</code></pre></details></figure>\n`
          )
        },
        // Raw HTML is shown as text: pages are inserted as HTML, so only
        // what the renderer itself produces may become markup.
        html({ text }) {
          return escapeHtml(text)
        },
      },
    })

    const source = readFileSync(path.join(root, file), 'utf8')
    // The site serves these pages, so security scanners read them: a
    // private address in an example looks like an internal-address leak
    // (ZAP rule 2 fails CI). Examples use RFC 5737 ranges instead.
    for (const [i, line] of source.split('\n').entries()) {
      const ip = PRIVATE_IPV4.exec(line)
      if (ip) errors.push(`${file}:${i + 1}: private IPv4 address ${ip[0]}; use a documentation range (192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24)`)
    }
    const html = (marked.parse(source, { async: false }) as string)
      .replace(/<table>/g, '<div class="doc-table"><table>')
      .replace(/<\/table>/g, '</table></div>')
    if (!title) errors.push(`${file}: no "# " title`)

    const slug = slugOf.get(file)!
    ids.set(slug, pageIds)
    pages.set(slug, { slug, title, file, html: html.split(ASSET), assets })
  }

  for (const p of pending) {
    if (!ids.get(p.slug)?.has(p.hash)) errors.push(`${p.from}: link to missing anchor /docs/${p.slug}#${p.hash}`)
  }
  if (errors.length) throw new Error(`documentation has ${errors.length} problem(s):\n  ${errors.join('\n  ')}`)

  return { pages, nav: buildNav(root, pages, slugOf) }
}

/**
 * Navigation follows the sections of docs/README.md; documents it does
 * not list go under "More".
 */
function buildNav(root: string, pages: Map<string, DocPage>, slugOf: Map<string, string>): NavGroup[] {
  const groups: NavGroup[] = []
  const seen = new Set<string>([''])
  const marked = new Marked()
  for (const t of marked.lexer(readFileSync(path.join(root, 'docs/README.md'), 'utf8'))) {
    if (t.type === 'heading' && t.depth === 2) groups.push({ title: t.text, slugs: [] })
    const group = groups.at(-1)
    if (!group) continue
    marked.walkTokens([t], (l) => {
      if (l.type !== 'link') return
      const href = (l as Tokens.Link).href.split('#')[0]
      if (/^[a-z]+:/i.test(href) || !href) return
      let rel = path.posix.normalize(path.posix.join('docs', href))
      if (!rel.endsWith('.md')) rel = `${rel.replace(/\/$/, '')}/README.md`
      const slug = slugOf.get(rel)
      if (slug !== undefined && !seen.has(slug)) {
        seen.add(slug)
        group.slugs.push(slug)
      }
    })
  }
  const rest = [...pages.keys()].filter((s) => !seen.has(s) && !s.startsWith('diagrams/'))
  const nav = groups.filter((g) => g.slugs.length)
  if (rest.length) nav.push({ title: 'More', slugs: rest })
  return nav
}
