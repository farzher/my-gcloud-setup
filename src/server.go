package main

import "time"

const systemManagedHashFile = "/var/lib/cloud-charm/system-hash"

func systemScript(cfg config) string {
	mem := cfg.provider.memory()
	return `#!/bin/bash
set -Eeuo pipefail
export DEBIAN_FRONTEND=noninteractive
export NEEDRESTART_MODE=a

PACKAGES=(
  ca-certificates curl git openssh-client xz-utils logrotate util-linux procps
  wget postgresql nginx certbot python3-certbot-nginx ` + mem.swapPackage + `
)
MISSING=()
for package in "${PACKAGES[@]}"; do
  dpkg-query -W -f='${db:Status-Status}' "$package" 2>/dev/null | grep -qx 'installed' || MISSING+=("$package")
done
if [ "${#MISSING[@]}" -gt 0 ]; then
  apt-get update
  apt-get install -y --no-install-recommends "${MISSING[@]}"
fi

` + mem.swapSetup + `
install -d /etc/systemd/journald.conf.d
cat >/etc/systemd/journald.conf.d/90-cloud-small.conf <<'JOURNAL'
[Journal]
SystemMaxUse=64M
RuntimeMaxUse=64M
SystemKeepFree=256M
MaxRetentionSec=7day
MaxFileSec=1day
Compress=yes
JOURNAL
systemctl restart systemd-journald

cat >/etc/logrotate.d/nginx <<'LOGROTATE'
/var/log/nginx/*.log {
    daily
    rotate 5
    maxsize 5M
    missingok
    notifempty
    compress
    delaycompress
    create 0640 www-data adm
    sharedscripts
    postrotate
        invoke-rc.d nginx rotate >/dev/null 2>&1
    endscript
}
LOGROTATE
cat >/etc/logrotate.d/postgresql-common <<'LOGROTATE'
/var/log/postgresql/*.log {
    daily
    rotate 5
    maxsize 5M
    missingok
    notifempty
    compress
    delaycompress
    copytruncate
}
LOGROTATE
systemctl enable --now logrotate.timer >/dev/null 2>&1 || true

for d in /etc/postgresql/*/main; do
  [ -d "$d" ] || continue
  mkdir -p "$d/conf.d"
  cat >"$d/conf.d/90-cloud-low-memory.conf" <<'PG'
shared_buffers = ` + mem.postgresBuffers + `
work_mem = 2MB
maintenance_work_mem = 32MB
max_connections = 20
effective_cache_size = ` + mem.postgresCache + `
PG
done
systemctl enable --now postgresql nginx >/dev/null
systemctl restart postgresql

ROLE_EXISTS="$(su - postgres -c "psql -tAc \"SELECT 1 FROM pg_roles WHERE rolname='root'\"")"
if [ "$ROLE_EXISTS" != 1 ]; then
  su - postgres -c "createuser root"
fi
DB_EXISTS="$(su - postgres -c "psql -tAc \"SELECT 1 FROM pg_database WHERE datname='web'\"")"
if [ "$DB_EXISTS" != 1 ]; then
  su - postgres -c "createdb -O root web"
fi

# Pi and the website share the native Node LTS runtime.
(
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  cd "$tmp"
  dist=https://nodejs.org/dist/latest-v24.x
  case "$(dpkg --print-architecture)" in
    amd64) arch=x64 ;;
    arm64) arch=arm64 ;;
    *) echo 'Unsupported architecture for Node.js' >&2; exit 1 ;;
  esac
  curl -fsSL "$dist/SHASUMS256.txt" | grep " node-v[0-9.]*-linux-$arch[.]tar[.]xz$" >checksum
  archive=$(awk '{print $2}' checksum)
  curl -fsSLO "$dist/$archive"
  sha256sum -c checksum
  tar -xJf "$archive" -C /usr/local --strip-components=1 --no-same-owner
)

apt-get clean
rm -rf /var/lib/apt/lists/*
`
}

func systemManagedHash(cfg config) string {
	return contentHash(systemScript(cfg))
}

func setupSystem(cfg config) (commandResult, error) {
	var guest string
	if _, ok := cfg.provider.(oracleProvider); ok {
		guest = oracleGuestSetup
	}
	script := guest + systemScript(cfg) +
		"install -d -m 0755 /var/lib/cloud-charm\n" +
		"printf '%s\\n' " + shellQuote(systemManagedHash(cfg)) + " >" + shellQuote(systemManagedHashFile) + "\n"
	return runRemoteScript(cfg, 15*time.Minute, script)
}
