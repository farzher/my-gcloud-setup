package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

//go:embed incus.sh
var incusScript string

var friendName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,29}[a-z0-9]$`)
var friendID = regexp.MustCompile(`^[0-9a-f]{16}$`)

type incusProvider struct {
	// Resolved under the Oracle account before switching to guest settings.
	sshArgs                  []string
	hostAccount              string
	Name, ID, Domain, Status string
	CPU, RAM, Disk           int
}

func incusHost(p oracleProvider, cfg config, state cloudState) (incusProvider, error) {
	if cfg.Account != p.account() || state.Account != p.account() {
		return incusProvider{}, errors.New("Oracle host account mismatch")
	}
	if !state.VMExists {
		return incusProvider{}, errors.New("No managed server found. Set one up in Oracle Cloud first.")
	}
	if state.Instance.Status != "RUNNING" {
		return incusProvider{}, errors.New("Start the managed server in Oracle Cloud, then retry.")
	}
	args, err := p.interactiveSSHArgs(cfg)
	if err != nil {
		return incusProvider{}, err
	}
	if key, err := os.Stat(p.keyPath()); err != nil || !key.Mode().IsRegular() {
		return incusProvider{}, fmt.Errorf("Restore the managed Oracle SSH key at %s, then retry.", p.keyPath())
	}
	return incusProvider{hostAccount: p.account(), sshArgs: append([]string{"-o", "ForwardAgent=no"}, args...)}, nil
}

func (p incusProvider) hostInput(timeout time.Duration, input io.Reader, command string) (commandResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", append(p.sshArgs, command)...)
	cmd.Stdin = input
	return runExec(cmd)
}

func (p incusProvider) host(action string) (commandResult, error) {
	args := []string{action, p.Name, p.ID, p.Domain, fmt.Sprint(p.CPU), fmt.Sprint(p.RAM), fmt.Sprint(p.Disk), adminEmail}
	for i := range args {
		args[i] = shellQuote(args[i])
	}
	return p.hostInput(15*time.Minute, strings.NewReader(strings.ReplaceAll(incusScript, "\r\n", "\n")), "sudo -n bash -s -- "+strings.Join(args, " "))
}

func (p incusProvider) listFriends() ([]incusProvider, error) {
	r, err := p.host("list")
	if err != nil {
		return nil, errors.New(r.Stderr)
	}
	var guests []incusProvider
	if err = json.Unmarshal([]byte(r.Stdout), &guests); err != nil {
		return nil, err
	}
	for i := range guests {
		g := &guests[i]
		g.sshArgs, g.hostAccount = p.sshArgs, p.hostAccount
		if !friendName.MatchString(g.Name) || !friendID.MatchString(g.ID) || !validDomain(g.Domain) {
			return nil, errors.New("invalid Incus inventory")
		}
	}
	return guests, nil
}

func (p incusProvider) config(c config) config {
	c.Account, c.provider = "incus:"+p.hostAccount+":"+p.ID, p
	c.Project, c.Repo = "", c.repoFor(c.Account)
	c.setSite(c.Account, p.Name, p.Domain)
	// TLS terminates on the host, not in the guest.
	c.setHTTPSDeferred(c.Account, true)
	return c
}

func (p incusProvider) memory() memoryProfile {
	return memoryProfile{swapLabel: "No managed swap", swapReady: "true", postgresBuffers: "128MB", postgresCache: "512MB", nodeHeapMB: "512", webHigh: "640M", webMax: "768M", backupHigh: "256M", backupMax: "384M"}
}

func (p incusProvider) infrastructure(s cloudState) provisionPlan {
	return provisionPlan{{Name: stepVM, Ready: s.VMExists}}
}

func (p incusProvider) runInfrastructureStep(step stepName, c config, _ string) (config, string, commandResult, error) {
	if step != stepVM {
		return c, "", commandResult{}, errors.New("unknown guest setup step")
	}
	r, err := p.host("create")
	return c, p.Name, r, err
}

func (p incusProvider) publicIP(config) (string, commandResult, error) {
	return "", commandResult{}, errors.New("Incus uses host HTTPS")
}

// Match the host-owned identity even after a name is reused.
func (p incusProvider) guest(command string) string {
	if command == "" {
		command = "exec bash -l"
	}
	name := shellQuote("friend-" + p.Name)
	return `test "$(sudo -n incus config get ` + name + ` user.cloud-id)" = ` + shellQuote(p.ID) + ` && exec sudo -n incus exec ` + name + ` -- runuser -u agent -- env HOME=/home/agent bash -lc ` + shellQuote("cd /home/agent && "+command)
}

func (p incusProvider) interactiveSSHArgs(config) ([]string, error) {
	return p.sshArgs, nil
}
func (p incusProvider) runSSH(_ config, timeout time.Duration, command string) (commandResult, error) {
	return p.hostInput(timeout, nil, p.guest(command))
}
func (p incusProvider) upload(_ config, local, remote string) (commandResult, error) {
	f, err := os.Open(local)
	if err != nil {
		return commandResult{}, err
	}
	defer f.Close()
	return p.hostInput(2*time.Minute, f, p.guest("umask 077; set -C; cat >"+shellQuote(remote)))
}
func (p incusProvider) serverStatus(config) (commandResult, error)           { return p.host("status") }
func (p incusProvider) power(_ config, action string) (commandResult, error) { return p.host(action) }
func (p incusProvider) removeVM(config) (commandResult, error)               { return p.host("delete") }
