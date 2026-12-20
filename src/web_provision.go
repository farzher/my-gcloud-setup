package main

func buildWebProvisionScript(cfg config, serverName, piContext string) string {
	mem := cfg.provider.memory()
	return `set -Eeuo pipefail
export PATH="/usr/local/bin:$PATH"
APP=/website/app
DATA=/website/data
STATE=/var/lib/website
starter_files=()
install -d -m 0755 /website "$STATE"
install -d -m 0750 "$DATA"
mkdir -p "$APP/ops"

cd "$APP"
CURRENT_BRANCH="$(git symbolic-ref --short HEAD 2>/dev/null || true)"
if [ "$CURRENT_BRANCH" != main ]; then
  if git show-ref --verify --quiet refs/heads/main; then
    git checkout main
  else
    git checkout -b main
  fi
fi
if ! git diff --quiet -- .gitignore AGENTS.md ops/deploy.sh ops/ship.sh ops/status.sh ops/backup.sh ops/restore.sh; then
  echo 'Web setup found uncommitted changes in cloud-managed files; commit or discard them before retrying.' >&2
  exit 1
fi
if ! git diff --cached --quiet; then
  echo 'Web setup found staged application changes; commit or unstage them before retrying.' >&2
  exit 1
fi
git config pack.threads 1
git config pack.windowMemory 32m
# A retry can find starter files written before the first commit. Only
# stage existing untracked files if they still match the generated content.
install_starter() {
  local path="$1"
  if [ ! -e "$path" ]; then
    cat >"$path"
  elif git ls-files --error-unmatch -- "$path" >/dev/null 2>&1 || ! cmp -s "$path" -; then
    return 0
  fi
  starter_files+=("$path")
}
install_starter package.json <<'PACKAGE'
{
  "name": "web-server",
  "private": true
}
PACKAGE
install_starter server.js <<'SERVER'
const http = require('node:http');
const { execFile } = require('node:child_process');
const port = Number(process.env.PORT || 3000);
const databaseUrl = process.env.DATABASE_URL || 'postgresql:///web?host=/var/run/postgresql';

function databaseHealthy(callback) {
  execFile('/usr/bin/psql', [databaseUrl, '-tAc', 'SELECT 1'], { timeout: 1000 }, (error, stdout) => {
    callback(!error && stdout.trim() === '1');
  });
}

http.createServer((req, res) => {
  if (req.url === '/healthz') {
    databaseHealthy((databaseOK) => {
      res.writeHead(databaseOK ? 200 : 503, { 'content-type': 'application/json; charset=utf-8' });
      res.end(JSON.stringify({ web: 'ok', database: databaseOK ? 'ok' : 'error' }) + '\n');
    });
    return;
  }
  res.writeHead(200, { 'content-type': 'text/plain; charset=utf-8' });
  res.end('ready\n');
}).listen(port, '127.0.0.1');
SERVER

touch .gitignore
grep -qxF 'data/' .gitignore || echo 'data/' >> .gitignore
grep -qxF '.env' .gitignore || echo '.env' >> .gitignore
grep -qxF 'node_modules/' .gitignore || echo 'node_modules/' >> .gitignore
grep -qxF '*.log' .gitignore || echo '*.log' >> .gitignore

cat >AGENTS.md <<'AGENTS'
` + piContext + `AGENTS

# Picogram's service passes this directory to Pi via -cwd.
if [ ! -d /var/lib/picogram ]; then
  install -d -m 0700 /var/lib/picogram
fi
if [ ! -e /var/lib/picogram/cwd ] && [ ! -L /var/lib/picogram/cwd ]; then
  ln -sT "$APP" /var/lib/picogram/cwd
fi
cat >ops/deploy.sh <<'DEPLOY'
` + buildDeployScript() + `DEPLOY
cat >ops/ship.sh <<'SHIP'
` + buildShipScript() + `SHIP
cat >ops/status.sh <<'STATUS'
` + buildStatusScript() + `STATUS
cat >ops/backup.sh <<'BACKUP'
` + buildBackupScript() + `BACKUP
cat >ops/restore.sh <<'RESTORE'
` + buildRestoreScript() + `RESTORE
install_starter ops/nginx.conf <<'NGINX_APP'
# Site-specific Nginx rules. This file is tracked with the app and is included
# inside the managed server block. Pi may adapt it to the site's needs.
location / {
    proxy_pass http://127.0.0.1:3000;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection $connection_upgrade;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
}
NGINX_APP
chmod +x ops/deploy.sh ops/ship.sh ops/status.sh ops/backup.sh ops/restore.sh
ln -sf "$APP/ops/deploy.sh" /usr/local/bin/deploy-web
ln -sf "$APP/ops/ship.sh" /usr/local/bin/ship-web
ln -sf "$APP/ops/status.sh" /usr/local/bin/server-status
ln -sf "$APP/ops/backup.sh" /usr/local/bin/backup-web
ln -sf "$APP/ops/restore.sh" /usr/local/bin/restore-web

cat >/etc/systemd/system/web.service <<'SERVICE'
[Unit]
Description=Web application
After=postgresql.service network.target

[Service]
WorkingDirectory=/website/app
Environment=PORT=3000
Environment=DATA_DIR=/website/data
Environment=DATABASE_URL=postgresql:///web?host=/var/run/postgresql
Environment=NODE_ENV=production
Environment=HOME=/tmp
Environment=NODE_OPTIONS=--max-old-space-size=` + mem.nodeHeapMB + `
CPUWeight=200
MemoryHigh=` + mem.webHigh + `
MemoryMax=` + mem.webMax + `
TasksMax=128
UMask=0027
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=true
ProtectSystem=strict
ReadWritePaths=/website/data
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
LockPersonality=true
RestrictRealtime=true
ExecStart=/usr/local/bin/node server.js
Restart=on-failure
RestartSec=1
StandardOutput=journal
StandardError=journal
SyslogIdentifier=web

[Install]
WantedBy=multi-user.target
SERVICE

cat >/etc/systemd/system/web-backup.service <<'SERVICE'
[Unit]
Description=Web PostgreSQL and persistent-file backup to GitHub
After=postgresql.service network-online.target
Wants=network-online.target

[Service]
Type=oneshot
ExecStart=/usr/local/bin/backup-web
TimeoutStartSec=30min
CPUWeight=25
MemoryHigh=` + mem.backupHigh + `
MemoryMax=` + mem.backupMax + `
TasksMax=128
Nice=10
IOSchedulingClass=best-effort
IOSchedulingPriority=7
SERVICE
cat >/etc/systemd/system/web-backup.timer <<'TIMER'
[Unit]
Description=Daily web state backup

[Timer]
OnCalendar=*-*-* 03:15:00
Persistent=true
RandomizedDelaySec=15m

[Install]
WantedBy=timers.target
TIMER
systemctl daemon-reload
systemctl enable web.service >/dev/null
systemctl disable --now web-backup.timer >/dev/null

# Keep universal transport/compression behavior in the managed system config.
# Site-specific cache/static-delivery policy belongs in tracked ops/nginx.conf.
# Ubuntu's stock nginx.conf may already enable these HTTP-level directives.
# Remove the stock copies before defining our managed values so nginx -t stays
# valid across package versions and repeated provisioning runs.
sed -i -E '/^[[:space:]]*server_tokens[[:space:]]+(on|off)[[:space:]]*;/d; /^[[:space:]]*gzip[[:space:]]+(on|off)[[:space:]]*;/d' /etc/nginx/nginx.conf
if ! dpkg-query -W libnginx-mod-http-brotli-filter libnginx-mod-http-brotli-static >/dev/null 2>&1; then
  apt-get update
  apt-get install -y --no-install-recommends libnginx-mod-http-brotli-filter libnginx-mod-http-brotli-static
  apt-get clean
  rm -rf /var/lib/apt/lists/*
fi
cat >/etc/nginx/conf.d/90-cloud-performance.conf <<'NGINX_PERF'
server_tokens off;
etag on;

gzip on;
gzip_vary on;
gzip_proxied any;
gzip_comp_level 4;
gzip_min_length 1024;
gzip_static on;
gzip_types
    text/plain
    text/css
    application/json
    application/javascript
    application/manifest+json
    application/xml
    application/rss+xml
    application/wasm
    image/svg+xml;

brotli on;
brotli_comp_level 4;
brotli_min_length 1024;
brotli_static on;
brotli_types
    text/plain
    text/css
    application/json
    application/javascript
    application/manifest+json
    application/xml
    application/rss+xml
    application/wasm
    image/svg+xml;

map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      '';
}
NGINX_PERF

cat >/etc/nginx/sites-available/web <<'NGINX'
server {
    listen 80 default_server;
    listen [::]:80 default_server;
    server_name ` + serverName + `;
    include /website/app/ops/nginx.conf;
}
NGINX
ln -sf /etc/nginx/sites-available/web /etc/nginx/sites-enabled/web
rm -f /etc/nginx/sites-enabled/default
nginx -t >/dev/null
systemctl reload nginx

git config user.name Pi
git config user.email ` + shellQuote(adminEmail) + `
git add -- .gitignore AGENTS.md ops/deploy.sh ops/ship.sh ops/status.sh ops/backup.sh ops/restore.sh "${starter_files[@]}"
if ! git diff --cached --quiet; then
  git commit -m 'Configure web server' >/dev/null
fi
git push -u origin HEAD:main

# A fresh VM restores remote state before the first deployment or backup.
if [ ! -f "$STATE/initialized" ]; then
  /usr/local/bin/restore-web latest --no-restart
  touch "$STATE/initialized"
fi
/usr/local/bin/deploy-web
if [ ! -s "$STATE/last-backup-success" ]; then
  /usr/local/bin/backup-web
fi
systemctl enable --now web-backup.timer >/dev/null
`
}
