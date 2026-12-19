# Persona Browser Extension

Manifest V3 browser extension for Chrome, Edge, and other Chromium browsers. Select text on any webpage, write a short comment, and send it straight to your Persona main conversation without leaving the page.

See [`docs/web/browser-extension.md`](../docs/web/browser-extension.md) for architecture, pairing, and security details.

## Load unpacked in Chrome / Chromium

1. Open `chrome://extensions`.
2. Enable **Developer mode**.
3. Click **Load unpacked** and select this `browser-extension/` directory.
4. Click the Persona toolbar icon, enter your Persona address (for example `https://persona.example.com`), and pair using Browser QR Sign-in from your phone.

When updating an unpacked copy, replace the files in the same directory, click **Reload** on the Persona card in `chrome://extensions` and refresh existing tabs. Restarting the browser alone can leave the previous background script running. Finish any pending page notes before refreshing.

## Comment on a page

Select text on a web page, open the Persona toolbar popup and choose **Comment on selected text**. Review your comment and destination before sending. This works with all optional tools off.

Under **Page tools and shortcuts**, turn on the selection button, right-click menu, element picker or keyboard shortcuts individually. Existing saved choices and site rules stay in place. Unset options stay off, including after an update. No browser shortcut is assigned by default. With shortcuts on, Persona follows browser assignments or uses the keys shown in the popup on allowed pages.

## Run tests

```sh
node --test browser-extension/test/*.test.mjs
```
