package main

import "time"

const (
	chatGPTModel  = "gpt-6.3-astra"
	chatGPTEffort = "medium"
)

// LXC can't set up systemd credential mounts. Stage fresh copies on each
// start in a root-controlled directory; Picogram itself still runs as agent.
const picogramCredentials = `sudo -n bash -e <<'CREDENTIALS'
dir=/etc/systemd/system/picogram.service.d
file=$dir/zzzz-cloud-credentials.conf
rules='[Service]
LoadCredential=
Environment=CREDENTIALS_DIRECTORY=/run/picogram-credentials
ExecStartPre=+/usr/bin/install -d -o root -g agent -m 0710 /run/picogram-credentials
ExecStartPre=+/usr/bin/install -o root -g agent -m 0640 /etc/picogram/telegram-token /etc/picogram/allowed-users /run/picogram-credentials/
ExecStopPost=+/usr/bin/rm -rf -- /run/picogram-credentials'
if ! printf '%s\n' "$rules" | cmp -s - "$file"; then
  install -d -m 0755 "$dir"
  printf '%s\n' "$rules" >"$file"
  systemctl daemon-reload
  if [ -f /etc/systemd/system/picogram.service ]; then
    systemctl restart picogram.service
  fi
fi
CREDENTIALS
`

func picogramCommand(cfg config) string {
	var credentials, setup string
	if _, friend := cfg.provider.(incusProvider); friend {
		credentials = picogramCredentials
		// Picogram re-execs itself under sudo. Set tar options inside its shell
		// header so root doesn't restore archive IDs outside the guest's map.
		setup = `LC_ALL=C sed -i '1a export TAR_OPTIONS=--no-same-owner' ~/picogram.sh`
	}
	return `set -e
cd /website/app
` + credentials + `if command -v picogram >/dev/null; then exec picogram; fi
printf '%s\n' 'Root commands are required for website edits and deployment. Enable only for trusted Telegram users.'
wget -O ~/picogram.sh https://github.com/farzher/picogram/releases/latest/download/picogram.sh
` + setup + `
exec bash ~/picogram.sh`
}

// Provisioning runs under sudo, but Pi, OAuth and Picogram share the SSH user's home.
const piInstallScript = `#!/bin/bash
set -Eeuo pipefail
if ! pi --version >/dev/null 2>&1; then
  npm install -g --prefix /usr/local --ignore-scripts --no-audit --no-fund @earendil-works/pi-coding-agent
fi
sudo -Hu "$SUDO_USER" bash <<'PI'
set -eu
umask 077
mkdir -p ~/.pi/agent
cat >~/.pi/agent/settings.json <<'SETTINGS'
{
  "defaultProvider": "openai-codex",
  "defaultModel": "` + chatGPTModel + `",
  "defaultThinkingLevel": "` + chatGPTEffort + `"
}
SETTINGS
pi --version
PI
`

const piReady = `command -v pi >/dev/null && sudo -Hu "$SUDO_USER" node -e 'process.exit(require(process.env.HOME + "/.pi/agent/settings.json").defaultModel === "` + chatGPTModel + `" ? 0 : 1)' 2>/dev/null`

func installPi(cfg config) (commandResult, error) {
	return runRemoteScript(cfg, 10*time.Minute, piInstallScript)
}

func buildPiProjectContext(cfg config, domain string) string {
	context := `# Production website

You are Farzher's production web developer.
Be direct, fast, practical, and concise. Prefer the smallest straightforward implementation that fully solves the request.

- App repository: /website/app (` + cfg.Repo + `)
- Persistent files: /website/data via DATA_DIR
- Structured state: PostgreSQL database web
- Runtime: Nginx proxies to Node.js. systemd runs node server.js directly from /website/app.
- Site-specific Nginx rules: /website/app/ops/nginx.conf
- Ship changes: /usr/local/bin/ship-web
- Deploy current checkout: /usr/local/bin/deploy-web
- Status: /usr/local/bin/server-status
- Backup: /usr/local/bin/backup-web
- Restore: /usr/local/bin/restore-web
`
	if domain != "" {
		context += "- Domain: " + domain + "\n"
	}
	context += `
## Rules
- Implement requested changes directly and minimally; do not refactor unrelated code.
- The checkout, Git deploy key, database and web commands belong to root. Use sudo -n for writes and web commands. If unavailable, report that root access is required; do not change permissions.
- Keep commands serial and lightweight. Do not use browsers, computer-use, subagents, containers, or heavyweight tooling unless explicitly requested.
- Do not add or run tests, linters, type checks, benchmarks, or manual health checks unless explicitly requested; deploy-web performs the deployment health check.
- Put durable file bytes in DATA_DIR and structured/queryable state in PostgreSQL. Never put runtime data in the app repository.
- Tracked static assets belong in the app repo; mutable, generated, or user-created files belong under DATA_DIR and should be served from there rather than copied into the repo.
- Before shipping, remove discarded static-asset variants that are no longer referenced or intentionally retained.
- Treat production performance as a standing requirement: keep ops/nginx.conf appropriately optimized for the site's actual architecture and content whenever relevant, without allowing stale deployments, while preserving correct application behavior and /healthz.
- Keep GET /healthz lightweight and unauthenticated; return 200 only when the web app and PostgreSQL are healthy, and report both statuses in the response.
- After code changes, run sudo -n ship-web "<short commit message>", then reply when it succeeds. deploy-web validates and reloads Nginx before restarting/checking Node.
- If ship-web or deploy-web fails because of the code or dependencies you changed, diagnose the failure, fix it, and retry. Do not stop at the first self-caused failure.
- If the failure is external or infrastructural (for example auth, permissions, disk, database service, network, or an operation lock), or cannot be safely fixed from the requested change, report it instead of making unrelated server changes.
- Backups are automatic. Run backup-web when explicitly asked for a snapshot; restore only when explicitly asked.
`
	return context
}
