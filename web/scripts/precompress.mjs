// Writes .br and .gz copies of the text assets in dist/ so the web server
// can send them as they are (Caddy `precompressed`), instead of compressing
// on every request. Uses only Node's zlib; run after `vite build`.
import { readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { brotliCompressSync, constants, gzipSync } from 'node:zlib'

const root = new URL('../dist/', import.meta.url).pathname
const text = /\.(js|css|html|svg|json|txt|webmanifest)$/

function* files(dir) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name)
    if (statSync(p).isDirectory()) yield* files(p)
    else if (text.test(name)) yield p
  }
}

let raw = 0, br = 0, gz = 0
for (const p of files(root)) {
  const data = readFileSync(p)
  if (data.length < 512) continue // not worth a second request path
  const b = brotliCompressSync(data, { params: { [constants.BROTLI_PARAM_QUALITY]: 11, [constants.BROTLI_PARAM_SIZE_HINT]: data.length } })
  const g = gzipSync(data, { level: 9 })
  writeFileSync(p + '.br', b)
  writeFileSync(p + '.gz', g)
  raw += data.length; br += b.length; gz += g.length
}
console.log(`precompressed ${(raw / 1024).toFixed(1)} KiB -> brotli ${(br / 1024).toFixed(1)} KiB, gzip ${(gz / 1024).toFixed(1)} KiB`)
