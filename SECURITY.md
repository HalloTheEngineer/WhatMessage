# Security policy

## Reporting a vulnerability

Please do not open a public issue for security problems. Use GitHub's private
vulnerability reporting:

https://github.com/HalloTheEngineer/WhatMessage/security/advisories/new

Include the affected version or commit, reproduction steps, and the impact.

## Scope

WhatMessage links to WhatsApp as an unofficial companion device. The linked
session database contains the keys that authenticate that device. Treat it as a
secret:

- never commit `store.db`, `store.db-wal`, or `store.db-shm`
- never share the database, configuration, or logs containing pairing codes
- remove the device in WhatsApp if the database may have been exposed

The service is designed to be passive by default: it does not mark chats as
read and does not send read receipts. Message bodies are not written to the
journal unless you explicitly change the code.

## Supported versions

Only the latest commit on `main` is supported. There are no backports at this
time.

## WhatsApp account risk

This project uses an unofficial WhatsApp client. Use it at your own risk.
Automated, bulk, or spam messaging can result in account restrictions. The
project only needs to receive messages and send replies that you type.
