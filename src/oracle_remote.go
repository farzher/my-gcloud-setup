package main

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

func (c oracleClient) keyPath() string {
	return filepath.Join(filepath.Dir(configPath()), "oci-"+accountHash(c.tenancy))
}

func (c oracleClient) ensureKey() (string, error) {
	key := c.keyPath()
	if err := os.MkdirAll(filepath.Dir(key), 0700); err != nil {
		return "", err
	}
	_, priv := os.Stat(key)
	_, pub := os.Stat(key + ".pub")
	if os.IsNotExist(priv) && os.IsNotExist(pub) {
		if _, err := c.run(30*time.Second, "ssh-keygen", "-q", "-t", "rsa", "-b", "3072", "-N", "", "-f", key); err != nil {
			return "", fmt.Errorf("could not create Oracle SSH key; check OpenSSH installation and config directory permissions")
		}
	} else if priv != nil || pub != nil {
		return "", fmt.Errorf("incomplete Oracle SSH key pair; restore %s and its .pub file", key)
	}
	return key, nil
}

func (p oracleProvider) publicIP(cfg config) (string, commandResult, error) {
	if cfg.Account != p.account() || p.ip == "" || p.instanceID == "" {
		return "", commandResult{}, fmt.Errorf("refresh Oracle instance details before connecting")
	}
	return p.ip, commandResult{}, nil
}

func (p oracleProvider) interactiveSSHArgs(cfg config) ([]string, error) {
	ip, _, err := p.publicIP(cfg)
	if err != nil {
		return nil, err
	}
	// Pin the host to the instance, not to an ephemeral IP that OCI can reuse.
	return []string{"-i", p.keyPath(), "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "StrictHostKeyChecking=accept-new", "-o", "HostKeyAlias=oci-" + accountHash(p.instanceID), "ubuntu@" + ip}, nil
}

func (p oracleProvider) runSSH(cfg config, timeout time.Duration, command string) (commandResult, error) {
	args, err := p.interactiveSSHArgs(cfg)
	if err != nil {
		return commandResult{}, err
	}
	return p.run(timeout, "ssh", append(args, command)...)
}

func (p oracleProvider) upload(cfg config, local, remote string) (commandResult, error) {
	args, err := p.interactiveSSHArgs(cfg)
	if err != nil {
		return commandResult{}, err
	}
	host := args[len(args)-1]
	return p.run(2*time.Minute, "scp", append(args[:len(args)-1], local, host+":"+remote)...)
}

// OCI Ubuntu rejects web ingress at the guest even when the VCN allows it.
// Preserve Oracle's metadata and iSCSI rules rather than flushing the firewall.
const oracleGuestSetup = `set -Eeuo pipefail
cloud-init status --wait
for port in 80 443; do
  iptables -C INPUT -p tcp --dport "$port" -j ACCEPT 2>/dev/null || iptables -I INPUT -p tcp --dport "$port" -j ACCEPT
done
netfilter-persistent save
`
