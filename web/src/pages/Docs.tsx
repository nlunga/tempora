import { Page } from './Legal'

const ORIGIN = typeof window !== 'undefined' ? window.location.origin : ''

export function Docs() {
  const b = `${ORIGIN}/api/v1`
  return (
    <Page eyebrow="Documentation" title="Using Tempora" intro="A quick guide to the site, plus the public API for testing and automation.">
      <h2>Using the site</h2>
      <ol>
        <li>Open the home page. A temporary address is created for you automatically.</li>
        <li>Copy it and use it wherever you need an email address.</li>
        <li>Messages arrive in the inbox below the address within moments. You do not need to refresh.</li>
        <li>Open a message to read it and download its attachments.</li>
        <li>Extend the address if you need more time, create another one, or delete it when you are done.</li>
      </ol>
      <h3>Good to know</h3>
      <ul>
        <li>Your access to an inbox lives in this browser. Another browser or device cannot open it.</li>
        <li>Messages open as plain text. Choose HTML to see the original layout, rendered on a separate site in a frame with scripts disabled.</li>
        <li>Remote images (and the tracking pixels hidden among them) are blocked until you click “Load remote images”. Loading them lets the sender see your IP address and when you opened the email.</li>
        <li>Live updates pause when the tab is in the background and resume, with anything you missed, when you return.</li>
        <li>Tempora only receives mail. It cannot send or reply.</li>
      </ul>

      <h2>Public API</h2>
      <p>
        The site is built entirely on a versioned REST API under <code>/api/v1</code>, which you can use too. Responses are
        JSON: <code>{'{"data": ...}'}</code> on success, <code>{'{"error": {"code", "message", "request_id"}}'}</code> on
        failure. Creating an address returns its access key in a cookie, so use a cookie jar. State-changing requests must
        include the header <code>X-Tempora-Request: 1</code>.
      </p>
      <pre>
        <code>{`B=${b}
H='X-Tempora-Request: 1'

# Create an address (the access key is saved in ./jar)
curl -s -c jar -b jar -H "$H" -X POST $B/addresses

# List its messages, newest first
curl -s -b jar "$B/inbox/<addressId>?limit=20"

# Read a message and download an attachment
curl -s -b jar $B/messages/<messageId>
curl -s -b jar -OJ $B/attachments/<attachmentId>

# Delete the address and everything in it
curl -s -b jar -H "$H" -X DELETE $B/addresses/<addressId>`}</code>
      </pre>
      <table>
        <thead>
          <tr><th>Endpoint</th><th>Purpose</th></tr>
        </thead>
        <tbody>
          <tr><td><code>GET /domains</code></td><td>Receiving domains you may choose from</td></tr>
          <tr><td><code>POST /addresses</code></td><td>Create an address (optional body <code>{'{"domain": "..."}'}</code>)</td></tr>
          <tr><td><code>GET /addresses</code></td><td>Addresses this client holds</td></tr>
          <tr><td><code>POST /addresses/{'{id}'}/refresh</code></td><td>Extend the lifetime</td></tr>
          <tr><td><code>DELETE /addresses/{'{id}'}</code></td><td>Delete an address and its messages</td></tr>
          <tr><td><code>GET /inbox/{'{id}'}</code></td><td>Messages (<code>limit</code>, <code>cursor</code>, <code>q</code>, <code>sort</code>)</td></tr>
          <tr><td><code>DELETE /inbox/{'{id}'}</code></td><td>Delete all messages</td></tr>
          <tr><td><code>POST /inbox/{'{id}'}/delete</code></td><td>Delete selected messages</td></tr>
          <tr><td><code>GET /messages/{'{id}'}</code></td><td>One message (marks it read)</td></tr>
          <tr><td><code>DELETE /messages/{'{id}'}</code></td><td>Delete one message</td></tr>
          <tr><td><code>POST /messages/{'{id}'}/preview</code></td><td>Single-use link to the sanitised HTML (<code>{'{"remote_images": false}'}</code>)</td></tr>
          <tr><td><code>GET /attachments/{'{id}'}</code></td><td>Download an attachment</td></tr>
          <tr><td><code>GET /events</code></td><td>Live updates (Server-Sent Events)</td></tr>
        </tbody>
      </table>
      <p>
        Requests are rate limited; a <code>429</code> response includes <code>Retry-After</code>. Requests for an address or
        message you do not hold the key for return <code>404</code>, exactly as if it did not exist.
      </p>
    </Page>
  )
}

export function NotFound() {
  return (
    <Page eyebrow="404" title="Page not found" intro="This page does not exist. If you followed a link to a message, it may have been deleted or its address may have expired.">
      <p>
        <a href="/">Go to the home page</a> to get a temporary address.
      </p>
    </Page>
  )
}
