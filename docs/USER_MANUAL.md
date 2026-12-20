# User manual

Tempora gives you a temporary email address the moment you open the site.
Use it wherever you'd rather not give your real address, read what arrives,
and let it delete itself.

The screenshots are real captures of the application, taken with
Playwright from a test installation (`sh tests/e2e/docs/capture.sh`). That
installation uses the test domains `alpha.e2e.test` and `beta.e2e.test`
and 5-minute mailboxes, so the timers are shorter than the 2-hour default
you will see on a real site.

## Your address

Opening the site creates a private address for you. There is nothing to
sign up for.

![The homepage with a new temporary address](screenshots/01-homepage.png)

The address card shows the address, how long it has left, and its
controls:

![The address card](screenshots/02-generated-address.png)

| Control | What it does |
|---|---|
| **Copy** | Copies the address to the clipboard |
| QR code | Shows the address as a QR code, to use it on your phone |
| **Live** | New mail appears by itself. Without it, the inbox refreshes every 15 seconds |
| **Expires in** | Time left before the address and its mail are deleted |
| **Extend** | Adds more time, a limited number of times, up to the site's maximum lifetime |
| **Refresh** | Checks for new mail now |
| Domain list | Choose the domain for your next address (when the site offers a choice) |
| **New address** | Creates another address |
| Bin icon | Deletes this address and all its mail at once (asks first) |

Select **Copy** and the button confirms:

![The Copy button after copying](screenshots/03-copy-address.png)

## Reading mail

Mail appears in the inbox as soon as it arrives. Unread messages are
marked with a dot; a paperclip means attachments.

![The inbox with three messages](screenshots/04-inbox.png)

- **Search** filters by sender or subject.
- **Newest / Oldest** changes the order.
- Tick messages to delete several at once, or use **Clear inbox**.

Select a message to read it:

![A message shown as plain text](screenshots/05-message-viewer.png)

Messages open as **plain text** by default. That way images, styling and
tracking pixels aren't loaded, so the sender can't tell that you opened the
mail. Links are shown and clickable.

To see the original layout, choose **HTML**:

![The same message in the HTML view](screenshots/05-message-viewer-html.png)

The HTML version is cleaned on the server and displayed in an isolated,
locked-down frame on a separate site, where it can't run scripts or reach
your mailbox. Remote images stay blocked until you choose **Load remote
images** (loading them tells the sender you opened the message).

## Attachments

Attachments are listed under the message with their name and size. Select
one to download it. They are never opened in the browser.

![A message with two attachments](screenshots/06-attachments.png)

Attachments come from strangers and are not virus-scanned. Files that can
run programs (for example `.exe`, `.bat`, or documents with macros such as `.docm`) are marked with a warning. Only
open files you expected.

## More than one address

**New address** creates another one; your addresses appear as tabs above
the card, and each has its own inbox and timer. Choose a domain from the
list first if you want a specific one.

![A second address on another domain](screenshots/07-new-address.png)

There is a limit on how many active addresses one browser can have (5 by
default), and on how often new ones can be created, to prevent abuse.

## On your phone

The site works the same on a phone. The menu moves behind the ☰ button,
and a message replaces the list while you read it; **Inbox** takes you
back.

| Home | Inbox | Message |
|---|---|---|
| ![Mobile homepage](screenshots/08-mobile-home.png) | ![Mobile inbox](screenshots/08-mobile-inbox.png) | ![Mobile message](screenshots/08-mobile-message.png) |

## Dark mode

The three buttons at the top right choose light, system (follows your
device) or dark.

![Dark mode](screenshots/09-dark-mode.png)

## When something goes wrong

If the site can't reach its server, it says so and offers **Try again**.
Your address is not lost: it lives on the server until it expires.

![The error shown when the server cannot be reached](screenshots/10-error-state.png)

When an address expires, it and all its messages are deleted. The page
tells you, and **Get a new address** starts again.

![An expired address](screenshots/11-expired-mailbox.png)

## Privacy

- **No account.** Access to your inbox is a secret held only by your
  browser, in a cookie that scripts can't read. It never appears in links,
  so sharing a link doesn't share your inbox.
- **Only you can read it.** Anyone else who knows the address can send
  mail to it, but can't read it.
- **Gone means gone.** When an address expires or you delete it, its mail
  and attachments are deleted from the server. The address itself is never
  given to anyone else.
- **No tracking.** The site loads nothing from other companies: no
  analytics, ads or external fonts.
- **Cookies and devices.** Your addresses belong to this browser. Clearing
  cookies, using a private window that you close, or switching devices
  loses access to them.

## Good to know

- Tempora **only receives** mail. You can't send or reply from it.
- Use it for sign-ups, downloads and trials, not for accounts you'll need
  to recover later: once the address expires, password-reset mail can't
  reach you.
- Some sites refuse disposable addresses.

More answers: [FAQ.md](FAQ.md).
