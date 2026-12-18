// Splits plain email text into text and link parts so links can be
// rendered as anchors. Only http(s) and mailto links are recognised; the
// result is rendered as React text, never as HTML.

export type Part = { kind: 'text'; text: string } | { kind: 'link'; text: string; href: string }

const LINK = /\b(?:https?:\/\/[^\s<>"'`]+|mailto:[^\s<>"'`]+)/gi
// Trailing punctuation usually belongs to the sentence, not the URL.
const TRAILING = /[.,;:!?)\]}>'"]+$/

export function linkify(text: string): Part[] {
  const parts: Part[] = []
  let last = 0
  for (const m of text.matchAll(LINK)) {
    let url = m[0]
    const start = m.index ?? 0
    const trail = TRAILING.exec(url)
    if (trail) {
      // Keep a closing ")" when the URL itself contains "(".
      let cut = trail[0]
      if (cut.startsWith(')') && url.includes('(')) cut = cut.slice(1)
      url = url.slice(0, url.length - cut.length)
    }
    if (!isSafe(url)) continue
    if (start > last) parts.push({ kind: 'text', text: text.slice(last, start) })
    parts.push({ kind: 'link', text: url, href: url })
    last = start + url.length
  }
  if (last < text.length) parts.push({ kind: 'text', text: text.slice(last) })
  return parts
}

function isSafe(url: string): boolean {
  try {
    const u = new URL(url)
    return u.protocol === 'https:' || u.protocol === 'http:' || u.protocol === 'mailto:'
  } catch {
    return false
  }
}
