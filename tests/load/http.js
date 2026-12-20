// k6 HTTP load test for a Tempora test stack. Mailboxes, messages and
// attachments are seeded beforehand by smtpload (seed.json), so every
// request exercises real data. Run through tests/load/run.sh.
import http from 'k6/http'
import { check, sleep } from 'k6'
import { SharedArray } from 'k6/data'

const BASE = __ENV.BASE_URL || 'http://localhost:8188'
const DURATION = __ENV.DURATION || '2m'
const seeds = new SharedArray('seeds', () => JSON.parse(open(__ENV.SEED || './seed.json')))
const CSRF = { 'X-Tempora-Request': '1', 'Content-Type': 'application/json' }

const ALL_SCENARIOS = {
  // Visitors opening the site: page, script bundle, domain list, then
  // their (empty) address list.
  visitors: { executor: 'constant-arrival-rate', exec: 'visitor', rate: Number(__ENV.VISITOR_RATE || 20), timeUnit: '1s', duration: DURATION, preAllocatedVUs: 50, maxVUs: 200 },
  // New addresses being generated.
  create: { executor: 'constant-arrival-rate', exec: 'create', rate: Number(__ENV.CREATE_RATE || 5), timeUnit: '1s', duration: DURATION, preAllocatedVUs: 20, maxVUs: 100 },
  // Open inboxes refreshing every 1-3 s: a request-rate test. The app
  // itself uses the event stream and polls every 15 s only as a fallback.
  inbox: { executor: 'constant-vus', exec: 'inbox', vus: Number(__ENV.INBOX_VUS || 100), duration: DURATION },
  // Opening messages and downloading attachments.
  read: { executor: 'constant-arrival-rate', exec: 'read', rate: Number(__ENV.READ_RATE || 20), timeUnit: '1s', duration: DURATION, preAllocatedVUs: 30, maxVUs: 150 },
}
const chosen = (__ENV.SCENARIOS || 'visitors,create,inbox,read').split(',')

export const options = {
  scenarios: Object.fromEntries(chosen.map((n) => [n, ALL_SCENARIOS[n]])),
  thresholds: {
    http_req_failed: ['rate<0.01'],
    ...Object.fromEntries(chosen.map((n) => [`http_req_duration{scenario:${n}}`, ['p(95)<500']])),
  },
}

export function setup() {
  const html = http.get(`${BASE}/`).body
  const m = /src="(\/assets\/[^"]+\.js)"/.exec(html)
  return { asset: m ? m[1] : null }
}

export function visitor(data) {
  const page = http.get(`${BASE}/`, { tags: { name: 'page' } })
  check(page, { 'page 200': (r) => r.status === 200 })
  if (data.asset) http.get(`${BASE}${data.asset}`, { tags: { name: 'asset' } })
  http.get(`${BASE}/api/v1/domains`, { tags: { name: 'domains' } })
  const list = http.get(`${BASE}/api/v1/addresses`, { tags: { name: 'addresses' } })
  check(list, { 'addresses 200': (r) => r.status === 200 })
}

export function create() {
  const jar = http.cookieJar()
  jar.clear(BASE)
  const r = http.post(`${BASE}/api/v1/addresses`, '{}', { headers: CSRF, tags: { name: 'create' } })
  check(r, { 'created 201': (x) => x.status === 201 })
}

export function inbox() {
  const s = seeds[(__VU - 1) % seeds.length]
  const r = http.get(`${BASE}/api/v1/inbox/${s.mailbox_id}?limit=50`, { headers: { Cookie: s.cookie }, tags: { name: 'inbox' } })
  check(r, { 'inbox 200': (x) => x.status === 200 })
  // 1-3 s, mean 2 s: real tabs are not synchronised, so neither are these.
  sleep(1 + 2 * Math.random())
}

export function read() {
  const s = seeds[Math.floor(Math.random() * seeds.length)]
  const id = s.message_ids[Math.floor(Math.random() * s.message_ids.length)]
  const m = http.get(`${BASE}/api/v1/messages/${id}`, { headers: { Cookie: s.cookie }, tags: { name: 'message' } })
  check(m, { 'message 200': (x) => x.status === 200 })
  if (s.attachment_id) {
    const a = http.get(`${BASE}/api/v1/attachments/${s.attachment_id}`, { headers: { Cookie: s.cookie }, tags: { name: 'attachment' } })
    check(a, { 'attachment 200': (x) => x.status === 200 && x.body.length > 0 })
  }
}

export function handleSummary(data) {
  return { [__ENV.SUMMARY || 'k6-summary.json']: JSON.stringify(data, null, 2) }
}
