# Friend servers

**Friend servers** manages unprivileged Debian 13 Incus containers on your existing managed Oracle Cloud A1 server. This is not a VM boundary: guests share the kernel and public IP. Use a separate VPS for untrusted tenants. No Incus API, guest SSH port or additional dashboard is public.

## Connect

Run `run.bat`, choose **Friend servers**, and select the Oracle account that owns the host. Check the host label, tenancy suffix and IP before making changes. **R** rechecks that account; **A** returns to the account picker. The app uses the [Oracle Cloud](ORACLE.md) sign-in and discovery flow. If prompted, complete the usual OCI API key setup. The host must be a running managed A1 instance with a public IPv4 address. If it is missing or stopped, use **Oracle Cloud** from the main menu to set it up or start it, then retry.

The app verifies the managed VM, image and network, then shows the current IP and configured host domain. It skips the tenancy-wide storage and quota checks used for Oracle provisioning. All Incus operations use Oracle’s SSH destination, tenancy key and instance-specific host key verification, with agent forwarding disabled. No SSH alias, separate key or guest login is needed. **R** rechecks Oracle and refreshes the list.

Opening the menu only checks the host and lists guests. On an unprepared server, **Prepare host** is the only action. Press **Esc** to leave without making changes.

Before creating a guest, sign in with `gh auth login` as the configured GitHub owner. Keep the app's local config: it binds random guest IDs to repositories, never trusting a guest-supplied repository URL.

## Once on the host

Target: Ubuntu 24.04 with working Nginx, Certbot, HTTP/HTTPS ingress, Btrfs kernel support and space for a 40 GiB pool. Verify the displayed host and back it up before proceeding. **Friend servers → Prepare host** changes the Oracle VM only after you confirm with **Y**. This can install Incus and networking tools from apt. It creates `cloud-friends` storage and `friends0`, installs `/etc/cloud-friends.nft`, `/usr/local/sbin/cloud-friends-firewall` and an Incus service drop-in. Reserve these names for this app. The bridge rules allow DHCP, DNS, return traffic and outgoing public IPv4, not private networks, metadata or direct guest-to-guest traffic. Do not flush the firewall while guests are running.

Incus needs the host’s `br_netfilter` module for the IPv4 and IPv6 anti-spoofing filters on each guest NIC. **Prepare host** loads it and enables both bridge netfilter hooks system-wide, including after reboot, via `/etc/modules-load.d/cloud-friends.conf` and `/etc/sysctl.d/99-cloud-friends.conf`. These settings affect other Linux bridges on the host too.

If creation stopped at **Failed to start device "eth0"** because bridge filtering was unavailable, reopen **Friend servers** and confirm **Prepare host**. On an already prepared host this only repairs bridge filtering. Select the stopped guest and choose **Resume setup**, not **Start**: the guest still needs provisioning. Do not delete or recreate it.

The guest bridge is IPv4-only. **Create server** and **Resume setup** configure APT inside the guest to use IPv4 before installing packages. This does not affect the Oracle host’s APT settings. If **System** fails to connect to `deb.debian.org` even though DNS works, run **Resume setup** on the existing guest with the updated app. No rebuild, restart or **Prepare host** step is needed.

Before provisioning, **Create server** and **Resume setup** reload only the shared `inet cloud_friends` nftables table and replace `/etc/cloud-friends.nft` for subsequent boots. The forward chain accepts established or related replies toward `friends0`, then drops all other traffic toward the bridge. A negated combined state comparison incorrectly dropped replies after NAT. Incus still manages masquerading; Oracle’s firewall rules are unchanged by this refresh.

## Per friend

1. Point a dedicated domain's A record at the host. Prefer a separate domain from sensitive websites; avoid shared parent-domain cookies. This setup uses one IPv4 hostname per guest, not wildcard TLS.
2. **Create server** → `sandbox.example.com` (defaults: 1 CPU, 2 GiB memory, 10 GiB disk) or `sandbox.example.com 1 3 12`. The first label is the guest name. Confirm with Y. Total guest quotas are capped at 34 GiB to leave pool headroom.
3. The app sets up Pi, a new private GitHub repo with Actions disabled, Node, PostgreSQL, Nginx, deployment tools and scheduled backups. Host Nginx terminates HTTPS and proxies over a Unix socket to guest port 80. If DNS is still pending, use **Publish HTTPS** later. **Running** means the container is powered on, not that the install finished. If setup was interrupted, choose **Resume setup** before opening Pi or Picogram. Both require Pi and `/website/app`.
4. Select **Picogram**. Use a dedicated AI account and bot token, authorize only the intended Telegram ID and enable guest root commands if the friend should deploy. Anyone with guest root can read credentials in that guest, including the AI login and repo deploy key. Do not use host credentials. Share only the Telegram bot with the friend.

For either issue below, reopen **Picogram** with the updated app. No **Resume setup** or container restart is needed.

- `tar: Cannot change ownership`: the guest launcher sets `--no-same-owner` inside the downloaded installer so extraction under sudo ignores archive IDs outside the guest’s ID map.
- **Activating** repeatedly, with `CREDENTIALS_DIRECTORY` unset or `243/CREDENTIALS`: LXC clears `LoadCredential`, and re-enabling it can fail with `Protocol error`. The launcher writes `/etc/systemd/system/picogram.service.d/zzzz-cloud-credentials.conf` and, when it changes, reloads guest systemd and restarts Picogram if installed. No need to re-enter Telegram settings.

The drop-in disables systemd credential mounts for Picogram only. On each start, a guest-root hook copies the token and allowed IDs from root-only `/etc/picogram` into `/run/picogram-credentials` (`root:agent`, directory `0710`, files `0640`). Picogram runs as `agent` and reads the copies via `CREDENTIALS_DIRECTORY`. A stop hook removes them. Check **Show recent logs** for new errors if the bot doesn’t respond.

**Backup** runs the normal backup now. **Rebuild** backs up before replacing the guest and restores from the same repo. **Delete** removes the guest, proxy and certificate, not GitHub data. Revoke its GitHub deploy key and bot credentials when retiring it. Never rebuild or destroy the parent Oracle VM without first migrating its guests; parent website backups do not contain the Incus pool.

For a separate VPS, provision the same stack from the private `main` branch with a fresh deploy key, restore `backup` with `restore-web`, reconnect the AI account and bot, and switch DNS and TLS. Stop the old bot and backup timer before cutover. System packages, credentials, sessions and files outside the documented backup paths are not restored. This is not a one-click migration.
