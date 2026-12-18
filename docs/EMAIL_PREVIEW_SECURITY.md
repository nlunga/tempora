# Email preview security

Email HTML is untrusted input written by anyone who knows an address. Tempora
never inserts it into the application's own document. Plain text is the
default view; the HTML view is rendered by a **separate preview origin**
inside a sandboxed iframe. Four independent layers each prevent script
execution or credential access on their own:

| Layer | What it does | Where |
|---|---|---|
| 1. Sanitiser | Allowlist rebuild of the HTML: no scripts, handlers, active elements, dangerous URLs or CSS | `internal/api/preview/sanitize.go`, `css.go` |
| 2. Preview origin | Separate host that never receives application cookies and exposes no API | `deploy/caddy/Caddyfile` (preview site), `internal/api/preview/server.go` |
| 3. Preview CSP | `default-src 'none'`, no scripts, images only as allowed, plus the CSP `sandbox` directive | `preview.NewHandler` |
| 4. Iframe sandbox | `sandbox="allow-popups allow-popups-to-escape-sandbox"`: no scripts, opaque origin, no forms, no top navigation | `web/src/components/HtmlPreview.tsx` |

## Flow

```mermaid
sequenceDiagram
  participant B as Browser (app origin)
  participant A as tempora-api public :8080
  participant F as iframe (preview origin)
  participant P as tempora-api preview :8082
  B->>A: POST /api/v1/messages/{id}/preview (mailbox cookie, CSRF header)
  A-->>B: {url: https://preview.example/v/<ticket>}
  B->>F: <iframe sandbox src=url>
  F->>P: GET /v/<ticket> (no cookies)
  P-->>F: sanitised document + strict CSP
  F->>P: GET /v/<ticket>/i/<attachment> (inline images)
```

## Tickets

- 256-bit random token in the URL path, stored server-side as a SHA-256 hash.
- Scoped to **one message**. It cannot list, read, delete or reach anything
  else, and is not a mailbox credential.
- The document opens **once**. Inline images work until expiry: 60 seconds, or
  mailbox expiry if sooner.
- Issued only to the mailbox's credential holder, through the authorised,
  CSRF-protected public API; failures are the usual indistinguishable 404.
- Held in memory (at most 10 000 outstanding). A restart invalidates open
  previews, and the client simply requests a new ticket.
- Never logged: the preview listener logs route patterns (`GET /v/{token}`),
  not paths.

## Preview origin

- **Must be a different host** from the application. Cookies are scoped by
  host, not port, so a shared host would expose mailbox cookies. Startup fails
  when `TEMPORA_PREVIEW_ORIGIN` and `TEMPORA_APP_ORIGIN` share a hostname.
  Mailbox cookies are `__Host-` (host-only), so a sibling subdomain would not
  receive them either; a **separate registrable domain** is still recommended
  in production, so that nothing set on the parent domain can ever apply.
- Caddy proxies only `/v/*` to the API's dedicated preview listener (`:8082`).
  That listener has its own handler and shares no routes with the public or
  internal APIs. Caddy strips `Cookie` and `Authorization` from requests and
  `Set-Cookie` from responses; the handler also discards cookies and never sets
  any.
- Locally the app is `http://localhost:8088` and the preview is
  `http://127.0.0.1:8089`, which are different cookie hosts.

## Response headers (preview document)

```
Content-Security-Policy: default-src 'none'; style-src 'unsafe-inline';
  img-src data: <preview origin> [https: http: — only after opting in];
  base-uri 'none'; form-action 'none'; frame-ancestors <app origin>;
  sandbox allow-popups allow-popups-to-escape-sandbox
Cache-Control: no-store
Referrer-Policy: no-referrer
X-Content-Type-Options: nosniff
Cross-Origin-Resource-Policy: same-origin
X-Robots-Tag: noindex, nofollow
```

Because the CSP includes `sandbox`, a preview URL opened directly as a page
(outside the iframe) is still script-free and has an opaque origin.
`frame-ancestors` lets only the application frame it, which prevents
clickjacking from other sites. Every other path on the preview origin returns
404 with `default-src 'none'; frame-ancestors 'none'; sandbox`.

## Sanitiser

Built on the `golang.org/x/net/html` parser (the same HTML5 tree-building
algorithm browsers use), so the sanitiser sees the document the way a browser
would. The output is a newly built tree, re-serialised; nothing from the input
is copied verbatim.

- **Elements:** an allowlist of text, layout and table elements. Removed with
  their content: `script`, `style` (processed separately), `iframe`, `frame`,
  `object`, `embed`, `applet`, form controls, `svg`, `math`, media, `template`,
  `noscript`, `meta`, `link`, `base`, `title` and more. Unknown and Office
  elements (`o:p`, `form`, `picture`, …) are unwrapped and their text kept.
  Comments, including conditional comments, are dropped.
- **Attributes:** a presentational allowlist (`align`, `bgcolor`, `width`,
  `class`, …). No `on*` handlers, `srcset`, `formaction`, `srcdoc`, or
  namespaced attributes.
- **Links:** `http`, `https`, `mailto` and `#fragment` only. Every link gets
  `target="_blank" rel="noopener noreferrer nofollow"`. Control characters
  (`java\tscript:`) fail URL parsing and are dropped; entity-encoded schemes are
  decoded by the parser before checking.
- **Images:** `cid:` references are rewritten to the ticket's inline-image URL,
  but only for raster parts of the same message (PNG, JPEG, GIF, WebP; never
  SVG). `data:` is allowed only for raster image types. Remote `http(s)` images,
  including `background` attributes and CSS `url()`, are **removed unless the
  user opts in**, so tracking pixels cannot report an open.
- **CSS:** property allowlist; values containing `\` escapes, `expression`,
  `javascript:`, `-moz-binding`, `behavior`, `@import`, `image-set` or comments
  are dropped. `url()` is only allowed in `background(-image)`, through the same
  image rules. `position` is limited to `static`/`relative`, so email content
  cannot overlay the frame to imitate the interface. In `<style>` blocks, only
  plain rules and `@media` (two levels) are kept; `@import`, `@font-face`,
  `@keyframes` and other at-rules are dropped, and `<` is removed so a
  stylesheet can never close its element.
- **Limits:** input is already capped at 4 MiB at ingest. Output nesting is
  capped at 128 levels; input the parser refuses (over 512 levels) falls back to
  escaped plain text.

## Remote images

Off by default. "Load remote images" requests a new ticket with
`remote_images: true`; only then does the document keep `http(s)` images and
the CSP add `https: http:` to `img-src`. The UI explains the consequence before
and after: the image host (usually the sender) learns the reader's IP address
and when the message was opened. The choice applies to that one view and is
not stored.

## Tests

| Test | Covers |
|---|---|
| `preview/sanitize_test.go` | 40+ XSS vectors (script variants, handlers, `javascript:`/`vbscript:`/`data:` URLs incl. encoded and tab-split, SVG/MathML, mutation XSS, `<style>` breakouts, CSS `expression`/escapes/comments/`@import`/`@font-face`, overlays, forms, meta refresh, base, iframes, `srcset`); re-parse safety; preserved email formatting; image handling with and without opt-in; deep and malformed input |
| `preview/fuzz_test.go` | `FuzzSanitize`: after render and re-parse, only allowlisted elements, no handlers, only safe URL schemes, no remote images unless opted in, stylesheet cannot close its element |
| `preview/server_test.go` | CSP and headers, single use, expiry (incl. mailbox expiry), cross-mailbox tickets, inline images only for the ticket's message and raster types, no cookies, no other routes |
| `httpapi/preview_test.go` | Ticket issuance through the real API and store: authorisation, CSRF, other browsers get 404, `no_html`, disabled previews, end-to-end document through the preview handler |
| `config_test.go` | Preview and app origins must be valid origins on different hosts |
| `web/src/App.test.tsx` | HTML view: fixed sandbox (ignores a server-supplied value), ticket requests, remote image opt-in, unavailable state |

## Limitations

- No script means no automatic iframe height: the frame fills the viewer, and
  long messages scroll inside it.
- Remote images, once enabled, load directly from the sender's servers (no
  image proxy). That is the documented trade-off of opting in.
- CSS is allowlisted rather than fully parsed. Layout-only styling the
  allowlist does not cover is lost, which is a safe failure.
