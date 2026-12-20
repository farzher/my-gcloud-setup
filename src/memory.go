package main

type memoryProfile struct {
	swapLabel, swapPackage, swapSetup, swapReady       string
	postgresBuffers, postgresCache                     string
	nodeHeapMB, webHigh, webMax, backupHigh, backupMax string
}

func (googleProvider) memory() memoryProfile {
	return memoryProfile{
		swapLabel:       "512 MiB zram + 1 GiB disk swap",
		swapPackage:     "systemd-zram-generator",
		swapSetup:       googleSwap,
		swapReady:       `(swapon --show=NAME --noheadings | grep -qx /swapfile && [ "$(stat -c %s /swapfile)" = 1073741824 ] && swapon --show=NAME,PRIO --noheadings | grep -Eq '^/dev/zram0[[:space:]]+100$' && [ "$(cat /sys/block/zram0/disksize)" = 536870912 ])`,
		postgresBuffers: "64MB", postgresCache: "256MB",
		nodeHeapMB: "224", webHigh: "288M", webMax: "384M",
		backupHigh: "256M", backupMax: "384M",
	}
}

func (oracleProvider) memory() memoryProfile {
	return memoryProfile{
		swapLabel:       "No managed swap",
		swapReady:       "true",
		postgresBuffers: "1GB", postgresCache: "4GB",
		nodeHeapMB: "2048", webHigh: "3G", webMax: "4G",
		backupHigh: "1536M", backupMax: "2G",
	}
}

const googleSwap = `SWAP_BYTES=1073741824
if [ -f /swapfile ] && [ "$(stat -c %s /swapfile 2>/dev/null || echo 0)" != "$SWAP_BYTES" ]; then
  if swapon --show=NAME --noheadings | grep -qx /swapfile; then
    swapoff /swapfile
  fi
  rm -f /swapfile
fi
if [ ! -f /swapfile ]; then
  fallocate -l 1G /swapfile || dd if=/dev/zero of=/swapfile bs=1M count=1024 status=none
fi
chmod 600 /swapfile
if ! swapon --show=NAME --noheadings | grep -qx /swapfile; then
  mkswap /swapfile >/dev/null
  swapon /swapfile
fi
grep -q '^/swapfile ' /etc/fstab || echo '/swapfile none swap sw 0 0' >> /etc/fstab
cat >/etc/systemd/zram-generator.conf <<'ZRAM'
[zram0]
zram-size = 512
swap-priority = 100
ZRAM
systemctl daemon-reload
systemctl start dev-zram0.swap

cat >/etc/sysctl.d/90-cloud-low-memory.conf <<'SYSCTL'
vm.swappiness=60
vm.vfs_cache_pressure=100
SYSCTL
sysctl -p /etc/sysctl.d/90-cloud-low-memory.conf >/dev/null
`
