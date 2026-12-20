// Renders the documentation's Mermaid diagrams to SVG with mermaid-cli
// (in Docker), one file per diagram named after a hash of its source, and
// removes SVGs no diagram uses any more.
//
//   npm run docs:diagrams           render what is missing
//   npm run docs:diagrams -- --all  re-render everything
//   npm run docs:diagrams -- --check  only report (exit 1 if out of date)

import { execFileSync } from 'node:child_process'
import { copyFileSync, mkdirSync, mkdtempSync, readdirSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import path from 'node:path'
import { diagramPath, findDiagrams, RENDERED_DIR } from './docs.ts'

const MERMAID_CLI = 'minlag/mermaid-cli:11.4.2'
const root = path.resolve(import.meta.dirname, '../..')
const outDir = path.join(root, RENDERED_DIR)
const args = new Set(process.argv.slice(2))

const diagrams = findDiagrams(root)
const wanted = new Set(diagrams.map((d) => `${d.hash}.svg`))
mkdirSync(outDir, { recursive: true })
const present = new Set(readdirSync(outDir).filter((f) => f.endsWith('.svg')))
const unused = [...present].filter((f) => !wanted.has(f))
const todo = diagrams.filter((d, i) => (args.has('--all') || !present.has(`${d.hash}.svg`)) && diagrams.findIndex((x) => x.hash === d.hash) === i)

if (args.has('--check')) {
  for (const d of todo) console.log(`not rendered: ${d.file} (${d.hash}.svg)`)
  for (const f of unused) console.log(`unused: ${RENDERED_DIR}/${f}`)
  console.log(`${diagrams.length} diagrams, ${todo.length} not rendered, ${unused.length} unused`)
  process.exit(todo.length || unused.length ? 1 : 0)
}

for (const f of unused) {
  rmSync(path.join(outDir, f))
  console.log(`removed ${f}`)
}
if (todo.length) {
  const work = mkdtempSync(path.join(tmpdir(), 'tempora-diagrams-'))
  try {
    for (const d of todo) writeFileSync(path.join(work, `${d.hash}.mmd`), d.source.trim() + '\n')
    for (const d of todo) {
      // White background so diagrams stay readable in dark mode.
      execFileSync(
        'docker',
        ['run', '--rm', '-u', `${process.getuid?.() ?? 1000}`, '-v', `${work}:/data`, MERMAID_CLI, '-q', '-b', 'white', '-i', `/data/${d.hash}.mmd`, '-o', `/data/${d.hash}.svg`],
        { stdio: ['ignore', 'ignore', 'inherit'] },
      )
      copyFileSync(path.join(work, `${d.hash}.svg`), diagramPath(root, d.source))
      console.log(`rendered ${d.hash}.svg (${d.file})`)
    }
  } finally {
    rmSync(work, { recursive: true, force: true })
  }
}
console.log(`${diagrams.length} diagrams up to date`)
