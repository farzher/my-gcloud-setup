# cloud

A Windows TUI for Google Cloud, Oracle Cloud A1 and [Incus friend servers](INCUS.md) on the managed Oracle server.

## Run

Double-click `run.bat` or run:

```bat
go run ./src
```

Requires Go 1.25+. `run.bat` fast-forwards to the latest source and installs GitHub CLI with winget when possible. If Git cannot update cleanly, it stops instead of running stale code.

## Setup

1. Choose **Google Cloud** or **Oracle Cloud · A1**. To switch later, open Accounts and press Esc.
2. On Google, sign in with Browser / QR and select billing and a free-tier region. On Oracle, install the [OCI CLI](https://docs.oracle.com/en-us/iaas/Content/API/SDKDocs/cliinstall.htm) and OpenSSH, then follow the one-time browser setup for an API signing key. The app detects your home region and checks [eligibility and quotas](ORACLE.md). On Create, use **↑/↓** to select a size. **Enter** creates Standard or starts **Any** (Standard first, then Small). **Any (PAYG)** requires **Y** to confirm the larger allowance for this launch. Enhanced alone requires **Y** to accept possible charges. The app does not verify billing terms or trial expiry. Use **Upgrade to Enhanced** or **Downgrade to Standard** in the server menu to resize in place (running VMs reboot). Downgrade before your trial ends if staying free. Only the home region may be subscribed. Check monthly usage in OCI: overages can consume trial credits or incur charges.
3. Enter a domain such as `farzher.com`, or a plain server name.
4. Authorize GitHub if prompted when you start creation.
5. Let the Server screen provision the machine. No ChatGPT login is required.
6. For a domain, point its A record at the shown public IP and retry. Oracle keeps the IP across stop/start but **rebuild changes it**; update DNS again.
7. Optional: open **Pi** or **Picogram** to connect ChatGPT using the QR and device code. **Picogram** installs the Telegram gateway. Enter your numeric Telegram user ID and a bot token from [@BotFather](https://t.me/BotFather).

**Oracle sign-in:** Choose **Oracle Cloud → + Add my Oracle account**, select its home region, and enter a unique label such as `work`. If the browser is signed into the wrong Oracle account, sign out before starting setup. Check the tenancy ID suffix in the picker before connecting. Press **A** to switch accounts. Profiles for the same tenancy manage the same VM.

The app reads `cloud-always-free-api` and `cloud-always-free-api-<label>` profiles from `~/.oci/config`. Browser sign-in uses `oci setup bootstrap`. To connect remotely instead:

1. Choose **+ Connect a friend's Oracle account** under **Oracle Cloud** or **Friend servers**. Give each friend a unique label. The app copies a public key and saves the private key locally under `~/.oci`. Reuse the label only to resume that same exchange.
2. Send the copied public key. Ask your friend to use a dedicated OCI user with only the required permissions, choose **API Keys → Add API Key → Paste a public key**, and send back the **Configuration File Preview**. No password, OTP or private key is needed.
3. Copy the preview, press **P**, confirm the tenancy with your friend, then press **Enter**. The app checks the fingerprint and verifies the OCI session before adding the profile. Select the saved account to connect.

API keys are long-lived. [Oracle recommends rotating them at least every 90 days](https://docs.oracle.com/en-us/iaas/Content/Security/Reference/configuration_tasks.htm). Use a fresh label for a new key. Protect `~/.oci`: keys have the signed-in user’s permissions without further OTP prompts. Never share or commit them. To retire a profile, revoke its fingerprint under that user’s **API Keys** in OCI and remove only its section from the config.

**Oracle capacity:** The Create screen shows a snapshot of host capacity for all three sizes in each home-region availability domain. It refreshes every three minutes while open, or press **R** to refresh now. A banner and terminal bell (if enabled) alert you when the selected size becomes available. Standard is selected by default. Press **Enter** even when full to start automatic launch attempts. This is not a reservation, quota check or price quote. After confirmation, **Any** tries Standard in all quota-eligible home-region domains, then Small (1 OCPU / 6 GB). It never tries Enhanced. **Any (PAYG)** tries Enhanced first, then Standard, then Small. Use it only after verifying this tenancy includes 3,000 A1 OCPU-hours and 18,000 GB-hours per month and checking other usage. Use **Upgrade to Standard** later if Small launches. If all are full, keep the app open: it retries every three minutes. Press **R** to retry now or **Esc** during the countdown to cancel.

Google warns about unrelated Compute Engine VMs. Oracle rejects conflicting resources and checks the root compartment and its descendants. Use a tenancy administrator with read access throughout the tenancy. Keep the generated Oracle SSH key pair beside `config.json` safe; it is not included in website backups.

## What it creates

- Google: Debian 13 `e2-micro`, 30 GB `pd-standard`, reserved Premium IPv4
- Oracle: Ubuntu 24.04 ARM64 `VM.Standard.A1.Flex`, Small (1 OCPU / 6 GB), Standard (2 OCPUs / 12 GB) or Enhanced (4 OCPUs / 24 GB), 200 GB Balanced boot volume (full Always Free storage allowance), ephemeral IPv4. Destroy removes the VM, disk and IP but keeps the network for reuse.
- TCP 22 / 80 / 443
- Google: 512 MiB compressed zram swap (priority 100) ahead of 1 GiB disk swap; 224 MiB Node old space, 384 MiB each for web and backup services, 64 MiB PostgreSQL shared buffers.
- Oracle (both sizes): no managed swap; 2 GiB Node old space, 4 GiB web and 2 GiB backup service limits, 1 GiB PostgreSQL shared buffers.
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

Nginx proxies to `127.0.0.1:3000`. systemd runs `node server.js` directly from `/website/app` and restarts it if it crashes. This keeps npm out of memory while the site runs.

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

**Pi** opens an interactive session in `/website/app` with `gpt-6.3-astra` and medium thinking by default. **Picogram** installs the latest release on first use, then opens its settings menu on subsequent visits. On fresh installs, `/var/lib/picogram/cwd` links to `/website/app`, so Telegram opens the same project as terminal Pi. Both run as the VM's SSH user and share `~/.pi/agent` and the site's `AGENTS.md`. Defaults and project rules are in `src/pi.go`.

The website and deploy key belong to root. Leave Picogram's root commands off for read-only website access. Enabling them lets every allowed Telegram user direct Pi to edit and deploy the site **and run arbitrary commands as root**. Only allow IDs you trust with the whole VM.

To update Picogram, open **SSH** and run:

```sh
wget -O ~/picogram.sh https://github.com/farzher/picogram/releases/latest/download/picogram.sh && bash ~/picogram.sh
```
