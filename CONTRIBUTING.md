# Contributing

Thanks for improving WhatMessage.

## Development setup

Requirements:

- Go 1.26 or newer
- `gcc` (the SQLite driver uses cgo)
- Linux with KDE Plasma for end-to-end testing

Build and test:

```bash
go build ./...
go test -race ./...
go vet ./...
gofmt -l .
```

The local build can be installed with:

```bash
./scripts/install.sh
```

## Guidelines

- Keep the default configuration privacy-friendly: no message bodies in logs,
  no read receipts, no automatic marking as read.
- Add tests for pure logic such as message extraction, formatting, filtering,
  and D-Bus action handling.
- Do not commit session data, QR codes, phone numbers, or other personal
  identifiers.
- Use `gofmt` and keep the existing package layout.
- Keep dependencies minimal and explain new ones in the pull request.

## Pull requests

Describe the user-visible change, how you tested it, and whether it affects
pairing, notifications, opening chats, or inline replies. Screenshots of a test
notification are helpful for UI-facing changes.

## Security

Do not report vulnerabilities in a public issue. See [SECURITY.md](SECURITY.md).
