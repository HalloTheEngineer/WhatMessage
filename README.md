# WhatMessage

[![CI](https://github.com/HalloTheEngineer/WhatMessage/actions/workflows/ci.yml/badge.svg)](https://github.com/HalloTheEngineer/WhatMessage/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Relay incoming WhatsApp messages to your KDE desktop notifications, with an
optional native Qt 6 chat client.

WhatMessage is a small Go service that links to WhatsApp as a companion device
using [whatsmeow](https://github.com/tulir/whatsmeow). It runs as a **systemd
user service**, posts each incoming message to the KDE notification server over
D-Bus, and supports:

- native KDE notifications with sender/group names
- profile pictures as notification images
- mentions resolved to saved contact names
- click-to-open in the native UI or WhatsApp Web
- optional native Qt 6 chat client (chat list, history, composer)
- inline reply directly from the notification
- group chats, media labels, quoted-message previews
- muted chats and configurable ignore lists
- persistent WhatsApp session (no re-scan after a reboot)

There is no Docker component: the service talks to your session bus directly.

## Requirements

- Linux with KDE Plasma (inline replies require Plasma 5.18+; tested on 6.8)
- Go 1.26 or newer
- `gcc` (the SQLite driver uses cgo)
- A phone with WhatsApp

For the optional native UI:

- Qt 6 development files (`qt6-base-dev` on Debian/Ubuntu, `qt6-base` on Arch)
- `pkg-config`

## Install

```bash
git clone https://github.com/HalloTheEngineer/WhatMessage.git
cd WhatMessage
./scripts/install.sh
```

The installer builds `~/.local/bin/whatmessage`, installs the user unit, enables
it, and starts it. Show the pairing QR code with:

```bash
journalctl --user -u whatmessage -o cat -f
```

Scan it from **WhatsApp → Settings → Linked devices → Link a device**.

### Pair with a code instead of a QR code

Edit `~/.config/whatmessage/config.json`:

```json
{
  "pairingPhone": "491701234567"
}
```

Use the full international number without `+` or a leading zero. Then:

```bash
systemctl --user restart whatmessage
journalctl --user -u whatmessage -o cat -f
```

You can also set `WHATSAPP_PHONE=491701234567` in the environment before starting.
WhatsApp will show an 8-character code to enter on your phone.

## Commands

```bash
whatmessage run                  # run the relay (used by systemd)
whatmessage test-notify          # post a test notification
whatmessage test-notify --dry-run
whatmessage status               # service, connection and counter status
whatmessage status --json        # machine-readable status
whatmessage status --verbose     # show the full account JID
whatmessage config check         # validate the configuration
whatmessage logout               # unlink this device from WhatsApp
whatmessage version
```

`whatmessage` lives in `~/.local/bin`, which may not be on `PATH`; use the full
path if necessary.

## Native UI (optional)

WhatMessage can store messages locally and serve a native Qt 6 Widgets client.
The daemon stays headless and Qt-free; only `whatmessage-ui` links Qt.

### Enable

The UI is **opt-in** because it stores message text locally. Edit
`~/.config/whatmessage/config.json`:

```json
{
  "ui": {
    "enabled": true,
    "markReadOnOpen": false,
    "command": ""
  }
}
```

Then restart:

```bash
systemctl --user restart whatmessage
whatmessage-ui
```

- `ui.enabled` — store messages in `~/.local/share/whatmessage/messages.db`
  and start the local control API.
- `ui.markReadOnOpen` — reserved; read receipts are not sent automatically.
- `ui.command` — optional override for the `whatmessage-ui` binary path.

### Behavior

- Notification clicks open the chat in `whatmessage-ui`. If the UI is not
  installed or fails to launch, the existing `wa.me` / WhatsApp Web fallback
  is used.
- The UI talks to the daemon over `$XDG_RUNTIME_DIR/whatmessage/control.sock`
  (HTTP/JSON + SSE). The socket directory is `0700`, the socket `0600`; there
  is no network listener.
- Only one UI window runs. Launching `whatmessage-ui --chat <jid>` again
  forwards the JID to the existing window and raises it.
- The UI is launched via `systemd-run --user` so restarting the daemon does
  not kill the window.

### Visuals, photos, and composer

- The native client uses a WhatsApp-inspired light/dark palette, custom chat
  rows, message bubbles, day separators, quoted-message previews, delivery
  states, and a subtle original transcript wallpaper. It follows the desktop's
  light or dark window color.
- Profile photos load lazily only for visible sidebar rows and the selected
  chat header. Missing or failed photos use deterministic initials; painting a
  row never performs network or IPC work. The UI cache is bounded and late
  responses are keyed by JID so they cannot replace a newer selection.
- The daemon serves one photo at a time as `GET /v1/avatar?chat=<jid>` over the
  same Unix socket. It returns image bytes or `404`, validates a 2 MiB limit,
  and keeps WhatsApp and the on-disk avatar cache behind the daemon. There is
  no bulk avatar endpoint and no TCP listener.
- **Enter** sends the composer text; **Shift+Enter** inserts a newline.

### Chat sync and quoted replies

- The main list contains actual conversations only. Searching also includes
  saved contacts and joined groups; a live message promotes a directory entry
  to a conversation. Pinned conversations appear first, followed by effective
  server/local activity with stable name and JID tie-breaking.
- **Sync directory** explicitly refreshes saved-contact and joined-group
  metadata. It downloads no messages and is never run automatically. Existing
  chats keep their local unread, mute, pin, archive, and preview state.
- **Request recent metadata** explicitly requests up to 50 recent conversations
  (maximum 100) with zero messages per conversation. It imports only membership,
  names, and activity—never message bodies, unread counts, previews, or local
  flags—and preserves saved direct-chat names. Phone support varies, and some
  phones return no compatible response. A timeout is reported as unavailable;
  directory search remains available but is not WhatsApp Web's recent list.
- **Load older messages** requests up to 50 messages before the oldest local
  message in the open chat. Repeat the action to page further back. A chat needs
  at least one local message to anchor the request.
- While a request is active, **Request recent metadata** becomes **Cancel sync**.
  Progress, completion, and errors appear below the composer.
- Imported history is insert-only: it does not overwrite newer local messages,
  increment unread counts, send read receipts, or create notifications.
- Right-click a message and choose **Reply** to send a real quoted reply. The
  original protobuf payload is kept privately for messages stored after this
  feature was enabled; older rows fall back to their stored text.

The local API exposes these operations as `POST /v1/sync/recent` with
`{"conversations": 50}` (1–100; zero selects the default), `POST /v1/sync/directory`
(no parameters), `POST /v1/sync/history` with `{"chat": "<jid>", "count": 50}`
(`count` is 1–50), and `DELETE /v1/sync` to cancel. `GET /v1/chats` returns
conversations by default; `GET /v1/chats?includeDirectory=true` also returns
directory entries for search. `GET /v1/avatar?chat=<jid>` returns one profile
image or `404`. `GET /v1/events` reports sync lifecycle as `sync`
SSE events. `POST /v1/messages` accepts an optional `replyTo` message ID for a
quoted reply.

### Privacy

When `ui.enabled` is true, message bodies, original message payloads, sender
names, chat metadata and timestamps are stored in `messages.db` (mode `0600`).
Message bodies are
still never written to the system journal. Set `ui.enabled` back to `false`
to stop new storage; existing data stays until you delete `messages.db`.

### Build from source

```bash
make build       # daemon only, no Qt required
make build-ui    # native UI, requires Qt 6 dev files
make test        # core tests
make test-ui     # UI state, formatting, delegate, and avatar tests + vet
make smoke-ui    # light and dark offline fixture smoke tests
```

The fixture mode uses fixed in-memory data, never connects to the daemon, and
cannot send messages. To inspect both palettes:

```bash
QT_QPA_PLATFORM=offscreen ./whatmessage-ui --smoke-test --capture /tmp/whatmessage-light.png
QT_QPA_PLATFORM=offscreen ./whatmessage-ui --smoke-test --dark --capture /tmp/whatmessage-dark.png
```

## Configuration

The config is created on first run at `~/.config/whatmessage/config.json`.
Override it with `WHATMESSAGE_CONFIG=/path/to/config.json`.

| Key | Default | Meaning |
| --- | --- | --- |
| `notifications.showGroups` | `true` | Notify for group chats. |
| `notifications.ignoreMuted` | `true` | Skip chats muted in WhatsApp. |
| `notifications.maxAgeMinutes` | `5` | Ignore messages older than this; `0` disables the limit. |
| `notifications.maxBodyChars` | `300` | Maximum notification body length (20–4000). |
| `notifications.quotePreviewChars` | `0` | Characters of a referenced message to show; `0` shows only the `↪` reply marker (max 120). |
| `notifications.avatars` | `true` | Use profile pictures as the notification image. |
| `notifications.inlineReply` | `true` | Show KDE's inline reply action. |
| `notifications.clickToOpen` | `true` | Clicking the notification opens the chat. |
| `notifications.urgency` | `"normal"` | `low`, `normal` or `critical`. |
| `pairingPhone` | `""` | Pair with a code using this international number. |
| `ignoreJids` | `[]` | Skip these chats, e.g. `"1234567890"` or `"1234567890-123456@g.us"`. |
| `openCommand` | `"auto"` | Opener command. `auto` tries `xdg-open`, `kde-open6`, `kde-open`, then `gio open`. |
| `logLevel` | `"info"` | `debug`, `info`, `warn` or `error`. |
| `startupSyncTimeoutSeconds` | `3` | Buffer notifications briefly after connecting so mute state is loaded. |
| `keepaliveReconnectSeconds` | `90` | Force a reconnect after this many seconds of failed keepalive pings (30–600). |
| `ui.enabled` | `false` | Store messages locally and enable the native UI control API. |
| `ui.markReadOnOpen` | `false` | Reserved for automatic read receipts. |
| `ui.command` | `""` | Override the `whatmessage-ui` binary path. |

Message bodies are never written to the journal. Only chat names, counts and
errors are logged.

## How it works

```
WhatsApp phone
      │  multi-device protocol
      ▼
whatsmeow (Go, in-process)
      │
      ├─ messages.upsert ──▶ filters, mute check, name/avatar lookup
      │
      ├─ org.freedesktop.Notifications.Notify
      │       • summary = sender or group name
      │       • body = text or media label
      │       • icon = WhatMessage app icon
      │       • image = profile picture
      │       • actions = Open / Reply
      │
      └─ ActionInvoked / NotificationReplied
              • click → https://wa.me/<number> or WhatsApp Web
              • reply → whatsmeow SendMessage
```

The service is passive by default: it does **not** mark messages as read or send
read receipts. Replying from the notification sends a new WhatsApp message.

Group mentions are resolved locally from the WhatsApp contact store. The saved
contact name is preferred, followed by the person's WhatsApp push name, a
business name, the phone number, and finally the raw numeric ID if none of
those are known.

### Reliability

The systemd unit uses `Type=notify` and a 60-second watchdog. WhatMessage sends
`READY=1` after initialization and a watchdog ping every 30 seconds; if the
process wedges, systemd restarts it. The `keepaliveReconnectSeconds` setting
controls how long whatsmeow waits through failed keepalive pings before forcing
a reconnect.

A private status snapshot is written to
`~/.cache/whatmessage/status.json` and exposed by `whatmessage status`, including
connection state, keepalive failures, notification counts and the last error.

### Files

| Path | Purpose |
| --- | --- |
| `~/.config/whatmessage/config.json` | Configuration |
| `~/.local/share/whatmessage/store.db` | WhatsApp session and app state |
| `~/.cache/whatmessage/whatsapp.png` | Bundled fallback icon |
| `~/.cache/whatmessage/avatars/` | Cached profile pictures (7 days) |
| `~/.cache/whatmessage/status.json` | Private runtime status snapshot |
| `~/.local/share/whatmessage/messages.db` | Local message store (when `ui.enabled`) |
| `$XDG_RUNTIME_DIR/whatmessage/control.sock` | Local control API socket |
| `$XDG_RUNTIME_DIR/whatmessage/ui.sock` | Single-instance UI socket |
| `~/.local/share/applications/whatmessage.desktop` | Plasma app identity |
| `~/.local/share/icons/hicolor/256x256/apps/whatmessage.png` | Installed app icon |
| `~/.config/systemd/user/whatmessage.service` | systemd user unit |

Session data is private (`0600` files, `0700` directories). Do not share
`store.db`: it contains the keys that authenticate your linked device.

## Troubleshooting

### No notifications appear

```bash
systemctl --user status whatmessage
journalctl --user -u whatmessage -e
whatmessage test-notify
```

Make sure the notification server is reachable:

```bash
gdbus call --session --dest org.freedesktop.Notifications \
  --object-path /org/freedesktop/Notifications \
  --method org.freedesktop.Notifications.GetServerInformation
```

If the service cannot see your session bus, check:

```bash
systemctl --user show-environment | grep DBUS
```

The unit sets `DBUS_SESSION_BUS_ADDRESS=unix:path=%t/bus` itself.

### Clicking does not open a chat

The installer imports `DISPLAY`/`WAYLAND_DISPLAY` into the systemd user manager.
If you started the service before KDE was ready, restart it:

```bash
systemctl --user restart whatmessage
```

Direct chats open `https://wa.me/<number>`; groups open WhatsApp Web. If
WhatsApp Desktop is installed later, set `openCommand` to a custom command such
as `"whatsapp-desktop"` or leave it on `auto` and install a `whatsapp://`
handler.

### Inline reply is missing

Plasma exposes inline replies only when the notification supports the
`inline-reply` capability. Check with `test-notify`. Older notifications from
before a service restart cannot be replied to because the chat mapping is kept
in memory; new notifications work.

### Muted chats still notify

Mute state is read from WhatsApp's app-state store. It can take a moment after
the first pairing. Set `startupSyncTimeoutSeconds` higher (e.g. `8`) or add the
chat to `ignoreJids` as a hard override.

### Re-pair / unlink

```bash
systemctl --user stop whatmessage
whatmessage logout
systemctl --user start whatmessage
journalctl --user -u whatmessage -o cat -f
```

If logout fails (for example the phone is offline), remove the linked device in
WhatsApp, stop the service, delete `~/.local/share/whatmessage/store.db`, and
start it again.

### Update

```bash
cd /path/to/WhatMessage
git pull
./scripts/install.sh
```

### Uninstall

```bash
./scripts/uninstall.sh          # keep session/config
./scripts/uninstall.sh --purge  # remove everything
```

## Limitations

- Uses an unofficial WhatsApp client. This is not affiliated with WhatsApp.
  Use it at your own risk; automated or bulk messaging can get an account
  banned. This service only receives messages and sends replies you type.
- WhatsApp protocol changes can break whatsmeow. Update the library and rebuild
  if the connection stops working.
- Group click targets WhatsApp Web because there is no reliable deep link to an
  existing group chat.
- Messages older than `maxAgeMinutes` are not replayed as notifications after a
  restart.
- Notification text is visible in Plasma's notification history and lock screen
  according to your KDE privacy settings.

## Contributing

Bug reports, feature requests and pull requests are welcome. See
[CONTRIBUTING.md](CONTRIBUTING.md) for the development setup and guidelines.

For security issues, use GitHub's private vulnerability reporting as described
in [SECURITY.md](SECURITY.md).

## License

MIT. whatsmeow is licensed separately under MPL-2.0.
