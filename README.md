# cloud

A small Windows TUI that turns a Google account into one reproducible Debian web server.

## Run

Double-click `run.bat` or run:

```bat
go run .
```

Requires Go 1.25+. `run.bat` fast-forwards to the latest source and installs GitHub CLI with winget when possible. If Git cannot update cleanly, it stops instead of running stale code.

## Setup

1. Pick a Google account or sign in with Browser / QR.
2. Select billing.
3. Enter a domain such as `farzher.com`, or a plain server name.
4. Let the Server screen provision the machine.
5. Scan the QR code and enter Pi's device code to connect your ChatGPT subscription. Authorize GitHub when prompted.
6. For a domain, point its A record at the shown static IP and retry.
7. Select **Picogram** to install the Telegram gateway. Enter your numeric Telegram user ID and a bot token from [@BotFather](https://t.me/BotFather).

The TUI warns before creating resources when it can see unrelated Compute Engine VMs.

## What it creates

- Debian 13 `e2-micro`
- 30 GB `pd-standard`
- reserved Premium IPv4
- TCP 22 / 80 / 443
- 1 GB emergency swap
- Node.js, PostgreSQL, systemd, Nginx
- Certbot / Let's Encrypt when a domain is configured
- Pi using ChatGPT/Codex, with optional [Picogram](https://github.com/farzher/picogram) for Telegram
- one private GitHub repository with a write-enabled VM deploy key

## Website layout

Everything application-specific lives under one top-level folder, with a hard boundary between Git and runtime data:

```text
/website/
├── app/             # Git repository
│   ├── .git/
│   ├── AGENTS.md
│   ├── ops/
│   │   ├── ship.sh
│   │   ├── deploy.sh
│   │   ├── status.sh
│   │   ├── backup.sh
│   │   └── restore.sh
│   └── ...source files
└── data/            # persistent runtime files, never Git
```

Durable state is split cleanly:

- source, tracked static assets, and `.env` -> `/website/app` -> private GitHub `main`
- structured data -> PostgreSQL database `web`
- mutable/generated/user files -> `/website/data`
- PostgreSQL, durable files, and Picogram personality and memory -> private GitHub `backup`

Node receives:

```text
DATABASE_URL=postgresql:///web?host=/var/run/postgresql
DATA_DIR=/website/data
```

## Runtime and deployment

Nginx proxies directly to one systemd-managed Node process on `127.0.0.1:3000`. systemd restarts the process if it crashes.

The app must expose a lightweight unauthenticated `GET /healthz` endpoint that returns HTTP 200 only when both the web app and PostgreSQL are healthy and reports both statuses. The generated starter app implements this contract.

`/usr/local/bin/deploy-web` installs production dependencies only when package files changed, restarts `web.service`, and waits for the local web + database health checks before returning. If restart/readiness fails, it automatically prints a concise server diagnostic including recent web logs.

`/usr/local/bin/ship-web "message"` is the normal development finish command: it stages all changes, commits, pushes, then runs `deploy-web`. Any failure stops the chain, so deploy diagnostics are surfaced directly to Pi.

`/usr/local/bin/server-status` reports web/Nginx/PostgreSQL service state, `/healthz`, an independent database check, disk, memory, and swap. It shows recent web logs automatically when unhealthy; `server-status --logs` always includes them.

Deploy, backup, and restore share one lock so state-changing operations cannot overlap.

Dependencies use `npm ci` when `package-lock.json` exists. Without a lock file, deployment installs without generating one on the production checkout.

## Backups

`/usr/local/bin/backup-web` snapshots PostgreSQL and `/website/data` to the repository's private `backup` branch. It also includes two optional paths under `/var/lib/picogram/`:

- `SOUL.md` — Picogram's personality.
- `brain/` — `MEMORY.md` and all supporting notes, including nested files.

All bot users share these files. Keep secrets and private user information out of them. Backups reject symbolic links.

Retention:

- 7 daily
- 4 weekly
- 12 monthly
- unlimited yearly

A systemd timer runs daily around 03:15. Unchanged files deduplicate as Git blobs; individual database chunks or persistent files above roughly 90 MiB are split into GitHub-safe parts.

The default personality and project instructions (`AGENTS.md`) live in `main` and apply to both terminal Pi and Telegram. Pi credentials, settings, sessions, and all other Picogram state are excluded from snapshots. After a rebuild, reconnect ChatGPT and set up Telegram again.

## Restore and rebuild

`/usr/local/bin/restore-web` restores PostgreSQL and `/website/data` from `latest` or an explicit retained snapshot such as `daily/2026-08-26`. It then restores Picogram's `SOUL.md` and replaces the entire `brain/` folder with the saved notes. If either is absent from the snapshot, its current contents are left untouched.

Restore builds replacement state first, swaps it in only after validation, and rolls back database/files if the restored site does not become healthy.

Before a rebuild deletes the VM disk, the app creates a fresh remote server-state backup. A new VM then reinstalls the system, clones `main` to `/website/app`, restores the newest snapshot, deploys, and re-enables automatic backups.

There are no compatibility or migration layers for managed layouts. Rebuild is the clean cutover path when the architecture changes.

## Pi and Telegram

**Pi** opens an interactive session in `/website/app`. **Picogram** installs the latest release on first use, then opens its settings menu on subsequent visits. Both run as the VM's SSH user and share `~/.pi/agent` and the site's `AGENTS.md`. Defaults and project rules are in `pi.go`.

The website and deploy key belong to root. Leave Picogram's root commands off for read-only website access. Enabling them lets every allowed Telegram user direct Pi to edit and deploy the site **and run arbitrary commands as root**. Only allow IDs you trust with the whole VM.

To update Picogram, open **SSH** and run:

```sh
wget -O ~/picogram.sh https://github.com/farzher/picogram/releases/latest/download/picogram.sh && bash ~/picogram.sh
```
