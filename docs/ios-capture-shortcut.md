# iOS capture Shortcut

A one-time iOS Shortcuts setup that gives you a home-screen / share-sheet / Siri-voice "capture to Scheff" button. No engineering on the Scheff side; the Shortcut just hits the existing `/api/capture` endpoint on the tailnet.

## Why

The SPA capture form works on mobile but every capture requires: unlock phone → find Tailscale-served URL → wait for page hydration → type into the box → submit. That's enough friction to lose wandering thoughts.

iOS Shortcuts collapses that to: long-press home screen → "Capture", OR "Hey Siri, capture", OR Share-sheet → "Send to Scheff" from any app. Total time-to-capture: ~2 seconds.

## Prerequisites

- iOS / iPadOS with the Shortcuts app installed (built-in on all modern iOS).
- **Tailscale app installed on the iPhone** with the same login as the server. The Shortcut hits the tailnet URL — no public exposure.
- Verify by opening Safari on the phone and loading `https://<host>.<tailnet>.ts.net/` — if you see the SPA, the Shortcut will work too.

## The endpoint

The Shortcut POSTs form-encoded data to:

```
URL:     https://<host>.<tailnet>.ts.net/api/capture
Method:  POST
Body:    form-encoded, single field
           text=<the capture text>
Headers: Content-Type: application/x-www-form-urlencoded  (Shortcuts sets this automatically for form bodies)
Auth:    None at the SPA layer — the SPA holds the n8n token server-side and attaches it before forwarding.
         The Tailscale network IS the access control.
```

The SPA returns an HTML fragment (the same one the web capture form gets). The Shortcut doesn't need to parse it; it just needs to know the HTTP status is 2xx.

## Build the Shortcut (manual setup, ~5 minutes)

1. **Open the Shortcuts app** → bottom tab "Shortcuts" → tap the **+** in the top-right to create a new one.
2. Tap the Shortcut name at the top, rename to **"Capture"**.
3. Tap the **i** (info) icon at the bottom and turn on:
   - **Show in Share Sheet** (so you can share text/URLs from any app into Scheff).
   - **Pin to Home Screen** (optional — gives you a tappable icon).
   - **Show on Apple Watch** (optional — wrist-dictation works the same way).
4. Add actions one at a time using the search bar at the bottom:

   **Action 1: Get input.** Search **"Ask for Input"**. Configure:
   - Input Type: **Text**
   - Prompt: `What's on your mind?`
   - Default Answer: (leave empty)

   This gives you a text prompt when the Shortcut runs manually. When it runs from the share sheet, Shortcuts automatically substitutes the shared content for the input — no separate handling needed.

5. **Action 2: Send it.** Search **"Get Contents of URL"** (despite the name, this is how Shortcuts does HTTP). Configure:

   - URL: `https://<host>.<tailnet>.ts.net/api/capture` (replace `<host>` and `<tailnet>` with your server's name and tailnet).
   - Method: **POST**
   - Request Body: **Form**
     - Tap **Add new field** → key `text`, value: tap the value field and from the variable picker pick **"Provided Input"** (the result of Action 1).

6. **(Optional) Action 3: Confirmation toast.** Search **"Show Notification"** or **"Vibrate Device"**. Either makes "did it send?" obvious without you having to look at the response.

7. Tap **Done** (top-right).

## Use it

| Trigger | How |
|---|---|
| Home-screen tap | Long-press a blank spot on the home screen → **+** → search "Capture" → "Add". |
| Siri voice | "Hey Siri, Capture" — Siri prompts for input, you dictate, it sends. |
| Share sheet | In any app (Safari, Mail, Photos with text recognition, etc.) tap **Share** → scroll to "Capture". Shortcut runs with the shared content as input. |
| Lock screen widget | Settings → Lock Screen → customize → add Shortcut widget pinned to Capture. |
| Apple Watch | Wrist-raise → "Hey Siri, Capture" or open the Shortcuts complication. |

## Offline behavior

iOS Shortcuts queues actions when the network is unavailable. If you trigger Capture without Tailscale connectivity (poor cell coverage, airplane mode, etc.), the POST fails immediately but the **input you provided is still in the Shortcut's run history**. You can retry by opening Shortcuts → My Shortcuts → tap and hold "Capture" → "Last Run" → re-run.

For truly robust offline, Shortcuts has a "Retry" action you can wrap around "Get Contents of URL" — search for it and add it before action 2 if poor coverage is a frequent issue.

A more durable offline-first solution (PWA + IndexedDB draft queue served from the SPA) is on the [roadmap](roadmap.md).

## Verify

After setup, run the Shortcut and capture some test text. Within a few seconds the .md file should appear in `00_Inbox/`. Check via the SPA at `https://<host>.<tailnet>.ts.net/` — the capture should show with your typed text as the title (per commit that introduced front-matter `title:` field).

If the SPA shows the capture with a kebab-case slug as title instead of your readable text, the `capture.json` workflow on n8n hasn't been re-imported since the title-field change shipped. Re-import `workflows/capture.json` in the n8n UI and re-test.

## Future enhancements

- **Voice-only capture without prompt:** swap Action 1 for **"Dictate Text"** with **"Stop Listening: On Pause"**. Then "Hey Siri, Capture" → you talk → Siri sends. No typing, no prompt screen.
- **Multiple Shortcuts for area-tagged capture:** when phase 2 ships `area` tagging, duplicate this Shortcut as "Capture Personal", "Capture Work", etc. Each adds a hidden form field like `area=personal` so the capture lands pre-tagged.
- **Photo capture via OCR:** the Photos app's text-selection + share-sheet flow lets you capture text from any image into Scheff in two taps.
