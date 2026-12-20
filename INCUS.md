# Friend servers

**Friend servers → Incus** manages unprivileged Debian 13 system containers on one existing server. This is not a VM boundary: guests share the kernel and public IP. Use a separate VPS for untrusted tenants. No Incus API, guest SSH port or additional dashboard is public.

## Once on your PC

In `%USERPROFILE%\.ssh\config`, point this alias at your Ubuntu host:

```sshconfig
Host cloud-incus
    HostName your-server.example.com
    User ubuntu
    IdentityFile ~/.ssh/your-host-key
    IdentitiesOnly yes
    ForwardAgent no
```

Connect once with `ssh cloud-incus`, verifying the host fingerprint independently. The operator needs passwordless sudo. Sign in with `gh auth login` as the configured GitHub owner. No Google or Oracle CLI session is needed. Keep the app's local config: it binds random guest IDs to repositories, never trusting a guest-supplied repository URL.

## Once on the host

Target: Ubuntu 24.04 with working Nginx, Certbot, HTTP/HTTPS ingress, Btrfs kernel support and space for a 40 GiB pool. Start with a disposable host. Run `run.bat`, select **Friend servers → Prepare host**, review and press Y. This can install Incus and networking tools from apt. It creates `cloud-friends` storage and `friends0`, installs `/etc/cloud-friends.nft`, `/usr/local/sbin/cloud-friends-firewall` and an Incus service drop-in. Reserve these names for this app. The bridge rules allow DHCP, DNS, return traffic and outgoing public IPv4, not private networks, metadata or direct guest-to-guest traffic. Do not flush the firewall while guests are running.

## Per friend

1. Point a dedicated domain's A record at the host. Prefer a separate domain from sensitive websites; avoid shared parent-domain cookies. This setup uses one IPv4 hostname per guest, not wildcard TLS.
2. **Create server** → `sandbox.example.com` (defaults: 1 CPU, 2 GiB memory, 10 GiB disk) or `sandbox.example.com 1 3 12`. The first label is the guest name. Confirm with Y. Total guest quotas are capped at 34 GiB to leave pool headroom.
3. The app sets up Pi, a new private GitHub repo with Actions disabled, Node, PostgreSQL, Nginx, deployment tools and scheduled backups. Host Nginx terminates HTTPS and proxies over a Unix socket to guest port 80. If DNS is still pending, use **Publish HTTPS** later. Use **Refresh** and **Resume setup** after an interrupted install.
4. Select **Picogram**. Use a dedicated AI account and bot token, authorize only the intended Telegram ID and enable guest root commands if the friend should deploy. Anyone with guest root can read credentials in that guest, including the AI login and repo deploy key. Do not use host credentials. Share only the Telegram bot with the friend.

**Backup** runs the normal backup now. **Rebuild** backs up before replacing the guest and restores from the same repo. **Delete** removes the guest, proxy and certificate, not GitHub data. Revoke its GitHub deploy key and bot credentials when retiring it. Never rebuild or destroy the parent Oracle VM without first migrating its guests; parent website backups do not contain the Incus pool.

For a separate VPS, provision the same stack from the private `main` branch with a fresh deploy key, restore `backup` with `restore-web`, reconnect the AI account and bot, and switch DNS and TLS. Stop the old bot and backup timer before cutover. System packages, credentials, sessions and files outside the documented backup paths are not restored. This is not a one-click migration.
