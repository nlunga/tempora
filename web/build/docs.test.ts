import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { afterEach, describe, expect, it } from 'vitest'
import { diagramHash, findDiagrams, renderDocs, slugFor } from './docs.ts'

const MERMAID = 'flowchart LR\n  a --> b'
// A minimal PNG header: signature, IHDR length and type, 640x480.
const PNG = Buffer.concat([
  Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 13]),
  Buffer.from('IHDR'),
  Buffer.from([0, 0, 2, 128, 0, 0, 1, 224]),
])

const roots: string[] = []
afterEach(() => roots.splice(0).forEach((r) => rmSync(r, { recursive: true, force: true })))

function repo(files: Record<string, string | Buffer>) {
  const root = mkdtempSync(path.join(tmpdir(), 'tempora-docs-test-'))
  roots.push(root)
  const all: Record<string, string | Buffer> = {
    'CHANGELOG.md': '# Changelog\n',
    'docs/diagrams/README.md': '# Diagrams\n',
    'docs/README.md': '# Docs\n\n## Using it\n\n- [Guide](GUIDE.md)\n',
    ...files,
  }
  for (const [f, body] of Object.entries(all)) {
    mkdirSync(path.dirname(path.join(root, f)), { recursive: true })
    writeFileSync(path.join(root, f), body)
  }
  return root
}

describe('slugFor', () => {
  it('maps file names to URL slugs', () => {
    expect(slugFor('docs/README.md')).toBe('')
    expect(slugFor('docs/ENVIRONMENT_VARIABLES.md')).toBe('environment-variables')
    expect(slugFor('docs/diagrams/README.md')).toBe('diagrams')
    expect(slugFor('docs/diagrams/cleanup-lifecycle.md')).toBe('diagrams/cleanup-lifecycle')
    expect(slugFor('CHANGELOG.md')).toBe('changelog')
  })
})

describe('renderDocs', () => {
  it('rewrites links, takes the title out and escapes raw HTML', () => {
    const r = repo({
      'docs/GUIDE.md': [
        '# The guide',
        '',
        '## Setting `X` up',
        '',
        'See [other](OTHER.md#part-two), [index](README.md), [here](#setting-x-up),',
        '[script](../deploy/run.sh), [folder](../deploy/) and [site](https://example.org).',
        '',
        '<script>alert(1)</script> and <b>bold</b>',
        '',
        '| a | b |',
        '|---|---|',
        '| 1 | 2 |',
      ].join('\n'),
      'docs/OTHER.md': '# Other\n\n## Part two\n',
      'deploy/run.sh': 'echo\n',
    })
    const page = renderDocs(r).pages.get('guide')!
    const html = page.html.join('')
    expect(page.title).toBe('The guide')
    expect(html).not.toContain('<h1')
    expect(html).toContain('<h2 id="setting-x-up">')
    expect(html).toContain('href="/docs/other#part-two"')
    expect(html).toContain('href="/docs"')
    expect(html).toContain('href="#setting-x-up"')
    expect(html).toContain('href="https://github.com/nlunga/tempora/blob/develop/deploy/run.sh"')
    expect(html).toContain('href="https://github.com/nlunga/tempora/tree/develop/deploy"')
    expect(html).toContain('href="https://example.org" rel="noopener noreferrer"')
    expect(html).toContain('&lt;script&gt;alert(1)&lt;/script&gt;')
    expect(html).not.toContain('<script')
    expect(html).not.toContain('<b>')
    expect(html).toContain('<div class="doc-table"><table>')
  })

  it('imports images and rendered diagrams with their sizes', () => {
    const r = repo({
      'docs/GUIDE.md': `# Guide\n\n## Flow\n\n![The inbox](shots/inbox.png)\n\n\`\`\`mermaid\n${MERMAID}\n\`\`\`\n`,
      'docs/shots/inbox.png': PNG,
      [`docs/diagrams/rendered/${diagramHash(MERMAID)}.svg`]: '<svg viewBox="0 0 500 100" width="100%"></svg>',
    })
    const page = renderDocs(r).pages.get('guide')!
    expect(page.assets).toEqual([path.join(r, 'docs/shots/inbox.png'), path.join(r, `docs/diagrams/rendered/${diagramHash(MERMAID)}.svg`)])
    expect(page.html).toHaveLength(3)
    expect(page.html[1]).toContain('alt="The inbox" width="640" height="480"')
    expect(page.html[2]).toContain('alt="Diagram: Flow" width="400" height="80"')
    expect(page.html[2]).toContain('Diagram source (Mermaid)')
    expect(findDiagrams(r)).toEqual([{ file: 'docs/GUIDE.md', source: MERMAID, hash: diagramHash(MERMAID) }])
  })

  it('fails on broken links, missing anchors, images and unrendered diagrams', () => {
    const r = repo({
      'docs/GUIDE.md': [
        '# Guide',
        '[a](NOPE.md) [b](OTHER.md#nowhere) [c](../missing.sh)',
        '![x](none.png) ![y](https://example.org/y.png)',
        '```mermaid',
        MERMAID,
        '```',
      ].join('\n\n'),
      'docs/OTHER.md': '# Other\n',
    })
    expect(() => renderDocs(r)).toThrow(
      /6 problem\(s\)[\s\S]*missing file NOPE\.md[\s\S]*missing file \.\.\/missing\.sh[\s\S]*missing image none\.png[\s\S]*remote image[\s\S]*not rendered[\s\S]*missing anchor \/docs\/other#nowhere/,
    )
  })

  it('rejects private IPv4 addresses, which scanners report as leaks', () => {
    const r = repo({ 'docs/GUIDE.md': '# Guide\n\nAllow `10.8.0.0/24` and 192.0.2.7.\n\n```\nhost 192.168.1.20\n```\n' })
    expect(() => renderDocs(r)).toThrow(/2 problem\(s\)[\s\S]*GUIDE\.md:3: private IPv4 address 10\.8\.0\.0[\s\S]*GUIDE\.md:6: private IPv4 address 192\.168\.1\.20/)
  })

  it('can skip the check of source files outside docs/ (container build)', () => {
    const r = repo({ 'docs/GUIDE.md': '# Guide\n\n[c](../deploy/missing.sh) [d](../deploy/)\n' })
    const html = renderDocs(r, { checkSourceLinks: false }).pages.get('guide')!.html.join('')
    expect(html).toContain('/blob/develop/deploy/missing.sh')
    expect(html).toContain('/tree/develop/deploy')
    expect(() => renderDocs(repo({ 'docs/GUIDE.md': '# G\n\n[x](OTHER.md)\n' }), { checkSourceLinks: false })).toThrow(/missing file OTHER\.md/)
  })

  it('builds the navigation from the index sections', () => {
    const r = repo({
      'docs/GUIDE.md': '# Guide\n',
      'docs/EXTRA.md': '# Extra\n',
      'docs/diagrams/flow.md': '# Flow\n',
    })
    expect(renderDocs(r).nav).toEqual([
      { title: 'Using it', slugs: ['guide'] },
      { title: 'More', slugs: ['extra', 'diagrams', 'changelog'] },
    ])
  })

  it('renders the real documentation without problems', () => {
    const docs = renderDocs(path.resolve(import.meta.dirname, '../..'))
    expect(docs.pages.size).toBeGreaterThan(30)
    expect(docs.pages.get('user-manual')!.assets.length).toBeGreaterThan(10)
  })
})
