#!/bin/bash
# Sent over the operator's SSH connection. No listener or guest credentials on the host.
set -Eeuo pipefail
fail() { echo "$*" >&2; exit 1; }

# Incus needs both bridge hooks for the anti-spoofing filters on eth0.
bridge_ready() {
  [ "$(sysctl -n net.bridge.bridge-nf-call-iptables 2>/dev/null)" = 1 ] &&
    [ "$(sysctl -n net.bridge.bridge-nf-call-ip6tables 2>/dev/null)" = 1 ]
}

prepare() {
  modprobe br_netfilter || fail "Bridge filtering requires br_netfilter for the host kernel $(uname -r). Check the installed Ubuntu kernel modules."
  echo br_netfilter >/etc/modules-load.d/cloud-friends.conf
  cat >/etc/sysctl.d/99-cloud-friends.conf <<'SYSCTL'
net.bridge.bridge-nf-call-iptables = 1
net.bridge.bridge-nf-call-ip6tables = 1
SYSCTL
  sysctl -p /etc/sysctl.d/99-cloud-friends.conf
  bridge_ready || fail 'Could not enable IPv4 and IPv6 bridge filtering on the host'
  # Repairing bridge filtering does not require rebuilding the network or firewall.
  if [ -e /etc/cloud-friends-ready ]; then return; fi
  nginx -t
  command -v certbot >/dev/null || fail 'Configure the host website and Certbot first'
  if ! command -v incus >/dev/null || ! command -v nft >/dev/null || ! command -v btrfs >/dev/null; then
    export DEBIAN_FRONTEND=noninteractive
    apt-get update
    apt-get install -y --no-remove --no-install-recommends incus nftables btrfs-progs dnsmasq-base
  fi
  for tool in incus python3 btrfs nft iptables; do command -v "$tool" >/dev/null || fail "Missing host dependency: $tool"; done
  systemctl start incus.service
  # A dedicated pool, no mounts or devices inherited from the default profile.
  if ! incus storage show cloud-friends >/dev/null 2>&1; then
    incus storage create cloud-friends btrfs size=40GiB
  fi
  incus storage show cloud-friends | grep -qx 'driver: btrfs' || fail 'Expected Btrfs storage'
  if ! incus network show friends0 >/dev/null 2>&1; then
    incus network create friends0 ipv4.address=auto ipv4.nat=true ipv6.address=none dns.mode=none
  fi
  install_isolation
  install_firewall
}

# Refresh only our table, both at preparation and when resuming existing guests.
install_isolation() (
  local gateway rules
  gateway=$(incus network get friends0 ipv4.address)
  rules=$(mktemp /etc/cloud-friends.nft.XXXXXX)
  trap 'rm -f "$rules"' EXIT
  cat >"$rules" <<'NFT'
add table inet cloud_friends
flush table inet cloud_friends
table inet cloud_friends {
  chain input {
    type filter hook input priority -50; policy accept;
    iifname "friends0" ct state established,related accept
    iifname "friends0" udp dport 67 accept
    iifname "friends0" ip daddr @GATEWAY@ meta l4proto {tcp, udp} th dport 53 accept
    iifname "friends0" drop
  }
  chain forward {
    type filter hook forward priority -50; policy accept;
    iifname "friends0" meta nfproto != ipv4 drop
    iifname "friends0" ip daddr { 0.0.0.0/8, 10.0.0.0/8, 100.64.0.0/10, 127.0.0.0/8, 169.254.0.0/16, 172.16.0.0/12, 192.0.0.0/24, 192.168.0.0/16, 198.18.0.0/15, 224.0.0.0/3 } drop
    # Negating the combined state mask compares against the exact value 0x06.
    oifname "friends0" ct state established,related accept
    oifname "friends0" drop
  }
}
NFT
  sed -i "s|@GATEWAY@|${gateway%/*}|" "$rules"
  nft -f "$rules"
  mv -f "$rules" /etc/cloud-friends.nft
)

install_firewall() {
  mkdir -p /etc/systemd/system/incus.service.d
  cat >/usr/local/sbin/cloud-friends-firewall <<'FW'
#!/bin/bash
set -eu
# Apply the restrictive earlier nft hook first. Oracle Ubuntu ends both
# INPUT and FORWARD with REJECT. Never flush or persist the host ruleset.
nft -f /etc/cloud-friends.nft
allow() {
  local chain=$1; shift
  iptables -w -C "$chain" "$@" -j ACCEPT 2>/dev/null || iptables -w -I "$chain" "$@" -j ACCEPT
}
allow INPUT -i friends0 -p udp -m multiport --dports 53,67
allow INPUT -i friends0 -p tcp --dport 53
allow FORWARD -i friends0 -o "$(ip -4 route show default | awk 'NR==1 {print $5}')"
allow FORWARD -o friends0 -m conntrack --ctstate ESTABLISHED,RELATED
FW
  chmod 0755 /usr/local/sbin/cloud-friends-firewall
  cat >/etc/systemd/system/incus.service.d/friends.conf <<'UNIT'
[Unit]
After=network-online.target netfilter-persistent.service nftables.service
Wants=network-online.target
[Service]
ExecStartPre=/usr/local/sbin/cloud-friends-firewall
UNIT
  systemctl daemon-reload
  /usr/local/sbin/cloud-friends-firewall
  systemctl enable --now certbot.timer
  touch /etc/cloud-friends-ready
}

inventory() {
  incus list --format=json | python3 -c '
import json,sys
out=[]
for g in json.load(sys.stdin):
    c=g["config"]
    if not g["name"].startswith("friend-") or not c.get("user.cloud-id"): continue
    out.append(dict(Name=g["name"][7:], ID=c["user.cloud-id"], Domain=c["user.cloud-domain"], Status=g["status"], CPU=int(c["limits.cpu"]), RAM=int(c["limits.memory"].removesuffix("GiB")), Disk=int(g["devices"]["root"]["size"].removesuffix("GiB"))))
print(json.dumps(sorted(out,key=lambda g:g["Name"])))'
}

create() {
  install_isolation
  if ! incus info "$vm" >/dev/null 2>&1; then
    [ ! -e "$site" ] || fail 'Guest proxy file already exists'
    inventory | python3 -c 'import sys,json
rows=json.load(sys.stdin)
if any(g["Domain"]==sys.argv[1] for g in rows): sys.exit("Domain already assigned")
if sum(g["Disk"] for g in rows)+int(sys.argv[2])>34: sys.exit("Not enough room in the guest pool")' "$domain" "$disk"
    if nginx -T 2>/dev/null | awk '/^[ \t]*server_name /{print}' | tr -s ' ;\t' '\n' | grep -Fx "$domain"; then fail 'Domain already in use on host'; fi
    incus init images:debian/13 "$vm" --no-profiles -s cloud-friends \
      -c user.cloud-id="$id" -c user.cloud-domain="$domain" -c security.privileged=false -c security.idmap.isolated=true \
      -c limits.cpu="$cpu" -c limits.memory="${ram}GiB" -c limits.memory.swap=false -c limits.processes=512
  fi
  owned
  if ! incus list "^$vm$" -c s -f csv | grep -qx RUNNING; then
    incus config device set "$vm" root size="${disk}GiB"
    if ! incus config device show "$vm" | grep -qx 'eth0:'; then
      incus config device add "$vm" eth0 nic network=friends0 name=eth0 security.port_isolation=true security.mac_filtering=true security.ipv4_filtering=true security.ipv6_filtering=true
    fi
    if ! incus config device show "$vm" | grep -qx 'website:'; then
      # A Unix socket cannot accidentally proxy another guest after IP reuse.
      incus config device add "$vm" website proxy listen="unix:/run/$vm.sock" connect=tcp:127.0.0.1:80 gid="$(id -g www-data)" mode=0660
    fi
    incus start "$vm"
  fi
  incus config set "$vm" boot.autostart=true
  incus exec "$vm" -- bash -ec '
    # friends0 is IPv4-only. Apply this to bootstrap and all later guest installs.
    cat >/etc/apt/apt.conf.d/99cloud-friends <<APT
Acquire::ForceIPv4 "true";
Acquire::Retries "3";
APT::Update::Error-Mode "any";
APT
    until getent ahostsv4 deb.debian.org >/dev/null; do
      if (( SECONDS >= 120 )); then
        echo "Cannot resolve deb.debian.org over IPv4. Check guest DHCP and DNS on friends0." >&2
        exit 1
      fi
      sleep 2
    done
    if ! command -v sudo >/dev/null; then apt-get update; apt-get install -y sudo; fi
    id agent >/dev/null 2>&1 || useradd -m -s /bin/bash agent
    echo "agent ALL=(ALL) NOPASSWD: ALL" >/etc/sudoers.d/agent
    chmod 0440 /etc/sudoers.d/agent'
}

publish() {
  mkdir -p /var/lib/cloud-acme
  tmp=$(mktemp)
  trap 'rm -f "$tmp"' EXIT
  cat >"$tmp" <<EOF
server {
    listen 80;
    server_name $domain;
    location ^~ /.well-known/acme-challenge/ { root /var/lib/cloud-acme; }
    location / { return 301 https://$domain\$request_uri; }
}
EOF
  if [ ! -e "$site" ]; then
    install -m 644 "$tmp" "$site"
    if ! nginx -t || ! systemctl reload nginx; then rm -f "$site"; fail 'Host nginx configuration failed'; fi
  fi
  certbot certonly --webroot -w /var/lib/cloud-acme --non-interactive --agree-tos -m "$email" --cert-name "$vm" -d "$domain" --keep-until-expiring --deploy-hook 'systemctl reload nginx'
  cat >>"$tmp" <<EOF
server {
    listen 443 ssl;
    server_name $domain;
    ssl_certificate /etc/letsencrypt/live/$vm/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/$vm/privkey.pem;
    location / {
        proxy_pass http://unix:/run/$vm.sock:;
        proxy_set_header Host $domain;
        proxy_set_header X-Forwarded-Proto https;
        proxy_set_header X-Forwarded-For \$remote_addr;
        proxy_ignore_headers X-Accel-Redirect;
    }
}
EOF
  cp "$site" "$site.previous"
  install -m 644 "$tmp" "$site"
  if ! nginx -t || ! systemctl reload nginx; then mv "$site.previous" "$site"; fail 'Host nginx configuration failed'; fi
  rm -f "$site.previous"
}

owned() {
  [ "$(incus config get "$vm" user.cloud-id)" = "$id" ] && [ "$(incus config get "$vm" user.cloud-domain)" = "$domain" ] || fail 'Guest identity changed; refresh first'
}
main() {
  # Listing must not create files or initialize Incus on a new host.
  if [ "$1" = list ]; then
    if [ -e /etc/cloud-friends-ready ] && bridge_ready; then inventory; else echo null; fi
    return
  fi
  exec 9>/run/cloud-friends.lock
  flock -n 9 || fail 'Another Incus operation is running'
  if [ "$1" = prepare ]; then prepare; return; fi
  [ -e /etc/cloud-friends-ready ] || fail 'Run Prepare host first'
  case $1 in
    create|start|reset) bridge_ready || fail 'Bridge filtering is unavailable. Refresh and run Prepare host.';;
  esac
  vm=friend-$2 id=$3 domain=$4 cpu=$5 ram=$6 disk=$7 email=$8
  site=/etc/nginx/conf.d/$vm.conf
  [[ $2 =~ ^[a-z][a-z0-9-]{0,29}[a-z0-9]$ && $id =~ ^[a-f0-9]{16}$ && $domain =~ ^[a-z0-9.-]+$ ]] || fail 'Invalid guest'
  if [ "$1" = create ]; then create; return; fi
  owned
  case $1 in
    publish) publish;;
    status) incus list "^$vm$" -c s -f csv;;
    reset) incus restart "$vm";;
    start|stop) incus "$1" "$vm";;
    delete)
      rm -f "$site"
      nginx -t && systemctl reload nginx || fail 'Host nginx reload failed'
      if [ -e "/etc/letsencrypt/renewal/$vm.conf" ]; then certbot delete --non-interactive --cert-name "$vm"; fi
      incus delete "$vm" --force;;
    *) fail 'Unknown action';;
  esac
}
main "$@" </dev/null
