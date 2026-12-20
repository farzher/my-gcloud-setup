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

// The host is an OpenSSH alias, not an OCI resource. Never forward the
// operator's agent or copy the host key into a guest.
const incusHost = "cloud-incus"

//go:embed incus.sh
var incusScript string

var friendName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,29}[a-z0-9]$`)
var friendID = regexp.MustCompile(`^[0-9a-f]{16}$`)

type incusProvider struct {
	Name, ID, Domain, Status string
	CPU, RAM, Disk           int
}

func hostArgs() []string {
	return []string{"-o", "BatchMode=yes", "-o", "ForwardAgent=no", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=10", incusHost}
}

func hostInput(timeout time.Duration, input io.Reader, command string) (commandResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", append(hostArgs(), command)...)
	cmd.Stdin = input
	return runExec(cmd)
}

func (p incusProvider) host(action string) (commandResult, error) {
	args := []string{action, p.Name, p.ID, p.Domain, fmt.Sprint(p.CPU), fmt.Sprint(p.RAM), fmt.Sprint(p.Disk), adminEmail}
	for i := range args {
		args[i] = shellQuote(args[i])
	}
	return hostInput(15*time.Minute, strings.NewReader(strings.ReplaceAll(incusScript, "\r\n", "\n")), "sudo -n bash -s -- "+strings.Join(args, " "))
}

func listFriends() ([]incusProvider, error) {
	r, err := (incusProvider{}).host("list")
	if err != nil {
		return nil, fmt.Errorf("%w: %s", err, r.Stderr)
	}
	var guests []incusProvider
	if err = json.Unmarshal([]byte(r.Stdout), &guests); err != nil {
		return nil, err
	}
	for _, g := range guests {
		if !friendName.MatchString(g.Name) || !friendID.MatchString(g.ID) || !validDomain(g.Domain) {
			return nil, errors.New("invalid Incus inventory")
		}
	}
	return guests, nil
}

func (p incusProvider) config(c config) config {
	c.Account, c.provider = "incus:"+p.ID, p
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

func (p incusProvider) interactiveSSHArgs(config) ([]string, error) { return hostArgs(), nil }
func (p incusProvider) runSSH(_ config, timeout time.Duration, command string) (commandResult, error) {
	return hostInput(timeout, nil, p.guest(command))
}
func (p incusProvider) upload(_ config, local, remote string) (commandResult, error) {
	f, err := os.Open(local)
	if err != nil {
		return commandResult{}, err
	}
	defer f.Close()
	return hostInput(2*time.Minute, f, p.guest("umask 077; set -C; cat >"+shellQuote(remote)))
}
func (p incusProvider) serverStatus(config) (commandResult, error)           { return p.host("status") }
func (p incusProvider) power(_ config, action string) (commandResult, error) { return p.host(action) }
func (p incusProvider) removeVM(config) (commandResult, error)               { return p.host("delete") }
