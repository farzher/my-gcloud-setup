package main

import (
	"errors"
	"strings"
	"time"
)

func ensureDNS(cfg config) (commandResult, error) {
	domain := cfg.domainFor(cfg.Account)
	if domain == "" {
		return commandResult{}, nil
	}
	ip, ipResult, err := cfg.provider.publicIP(cfg)
	if err != nil {
		return ipResult, err
	}
	if ip == "" {
		return ipResult, errors.New("static IP is missing")
	}
	script := `getent ahostsv4 ` + shellQuote(domain) + ` 2>/dev/null | awk '{print $1}' | grep -Fxq ` + shellQuote(ip)
	r, err := runRemoteScript(cfg, 30*time.Second, script)
	if err != nil {
		r.Stdout = strings.TrimSpace(r.Stdout + "\nSet A " + domain + " -> " + ip)
		return mergeResult(ipResult, r), errDNSRequired
	}
	return mergeResult(ipResult, r), nil
}

func ensureHTTPS(cfg config) (commandResult, error) {
	domain := cfg.domainFor(cfg.Account)
	if domain == "" {
		return commandResult{}, nil
	}
	script := `set -Eeuo pipefail
certbot --nginx --non-interactive --agree-tos --redirect --no-eff-email --email ` + shellQuote(adminEmail) + ` -d ` + shellQuote(domain) + `
systemctl enable --now certbot.timer >/dev/null 2>&1 || true
`
	r, err := runRemoteScript(cfg, 5*time.Minute, script)
	if err == nil {
		return r, nil
	}
	// If Certbot failed because DNS changed or has not propagated everywhere yet,
	// classify it as the same non-fatal pending-DNS state as the DNS step.
	dns, dnsErr := ensureDNS(cfg)
	if errors.Is(dnsErr, errDNSRequired) {
		return mergeResult(r, dns), errDNSRequired
	}
	return mergeResult(r, dns), err
}

func verifyServer(cfg config) (commandResult, error) {
	domain := cfg.domainFor(cfg.Account)
	systemHash := systemManagedHash(cfg)
	deployHash := contentHash(buildDeployScript())
	shipHash := contentHash(buildShipScript())
	statusHash := contentHash(buildStatusScript())
	backupHash := contentHash(buildBackupScript())
	restoreHash := contentHash(buildRestoreScript())
	contextHash := contentHash(buildPiProjectContext(cfg, domain))
	webHash := webManagedHash(cfg)
	script := `set -Eeuo pipefail
export PATH="/usr/local/bin:$PATH"
trap 'echo "verify failed at line $LINENO: $BASH_COMMAND" >&2' ERR
. /etc/os-release
case "$ID:$VERSION_ID:$(dpkg --print-architecture)" in
  debian:13:amd64|debian:13:arm64|ubuntu:24.04:arm64) ;;
  *) echo 'Unexpected server OS or architecture' >&2; exit 1 ;;
esac
` + cfg.provider.memory().swapReady + `
[ "$(cat ` + shellQuote(systemManagedHashFile) + `)" = "` + systemHash + `" ]
command -v node >/dev/null
command -v psql >/dev/null
command -v nginx >/dev/null
` + piReady + `
[ -d /website/app/.git ]
[ "$(cat ` + shellQuote(webManagedHashFile) + `)" = "` + webHash + `" ]
[ "$(git -C /website/app remote get-url origin)" = ` + shellQuote("git@github.com:"+cfg.Repo+".git") + ` ]
grep -qxF ` + shellQuote(githubKnownHost) + ` /root/.ssh/known_hosts
[ -d /website/data ]
[ -f /var/lib/website/initialized ]
[ -s /website/app/AGENTS.md ]
[ -x /website/app/ops/deploy.sh ]
[ -x /website/app/ops/ship.sh ]
[ -x /website/app/ops/status.sh ]
[ -x /website/app/ops/backup.sh ]
[ -x /website/app/ops/restore.sh ]
[ "$(sha256sum /website/app/ops/deploy.sh | awk '{print $1}')" = "` + deployHash + `" ]
[ "$(sha256sum /website/app/ops/ship.sh | awk '{print $1}')" = "` + shipHash + `" ]
[ "$(sha256sum /website/app/ops/status.sh | awk '{print $1}')" = "` + statusHash + `" ]
[ "$(sha256sum /website/app/ops/backup.sh | awk '{print $1}')" = "` + backupHash + `" ]
[ "$(sha256sum /website/app/ops/restore.sh | awk '{print $1}')" = "` + restoreHash + `" ]
[ "$(sha256sum /website/app/AGENTS.md | awk '{print $1}')" = "` + contextHash + `" ]
[ -x /usr/local/bin/deploy-web ]
[ -x /usr/local/bin/ship-web ]
[ -x /usr/local/bin/server-status ]
[ -x /usr/local/bin/backup-web ]
[ -x /usr/local/bin/restore-web ]
systemctl is-enabled --quiet web.service
systemctl is-active --quiet web.service
systemctl is-enabled --quiet web-backup.timer
systemctl is-active --quiet web-backup.timer
systemctl is-active --quiet nginx
systemctl is-active --quiet postgresql
nginx -t >/dev/null 2>&1
nginx -T 2>/dev/null | grep -F 'proxy_pass http://127.0.0.1:3000;' >/dev/null
WEB_HEALTHY=0
for _ in $(seq 1 20); do
  if curl -fsS -o /dev/null --connect-timeout 1 --max-time 1 http://127.0.0.1:3000/healthz; then
    WEB_HEALTHY=1
    break
  fi
  sleep 0.5
done
[ "$WEB_HEALTHY" = 1 ]
`
	if domain != "" && !cfg.httpsDeferredFor(cfg.Account) {
		cert := "/etc/letsencrypt/live/" + domain + "/fullchain.pem"
		script += `[ -s ` + shellQuote(cert) + ` ]
nginx -T 2>/dev/null | grep -F ` + shellQuote("ssl_certificate "+cert) + ` >/dev/null
`
	}
	script += `printf 'ready\n'
`
	return runRemoteScript(cfg, 90*time.Second, script)
}
