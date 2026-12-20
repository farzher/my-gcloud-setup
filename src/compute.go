package main

import (
	"bytes"
	tea "charm.land/bubbletea/v2"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

func ensureNetwork(cfg config) (commandResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var all commandResult
	exists, r, e := gcloudResourceExists(ctx, "compute", "networks", "describe", networkName, "--project="+cfg.Project)
	all = mergeResult(all, r)
	if e != nil {
		return all, e
	}
	if !exists {
		r, e = run(ctx, "gcloud", "compute", "networks", "create", networkName, "--project="+cfg.Project, "--subnet-mode=custom", "--quiet")
		all = mergeResult(all, r)
		if e != nil {
			return all, e
		}
	}
	exists, r, e = gcloudResourceExists(ctx, "compute", "networks", "subnets", "describe", subnetName, "--project="+cfg.Project, "--region="+cfg.region())
	all = mergeResult(all, r)
	if e != nil {
		return all, e
	}
	if !exists {
		r, e = run(ctx, "gcloud", "compute", "networks", "subnets", "create", subnetName, "--project="+cfg.Project, "--region="+cfg.region(), "--network="+networkName, "--range=10.10.0.0/24", "--quiet")
		all = mergeResult(all, r)
		if e != nil {
			return all, e
		}
	}
	exists, r, e = gcloudResourceExists(ctx, "compute", "firewall-rules", "describe", firewall, "--project="+cfg.Project)
	all = mergeResult(all, r)
	if e != nil {
		return all, e
	}
	if !exists {
		r, e = run(ctx, "gcloud", "compute", "firewall-rules", "create", firewall, "--project="+cfg.Project, "--network="+networkName,
			"--direction=INGRESS", "--allow=tcp:22,tcp:80,tcp:443", "--source-ranges=0.0.0.0/0", "--target-tags="+networkTag, "--quiet")
		all = mergeResult(all, r)
		if e != nil {
			return all, e
		}
	}
	return all, nil
}

func ensureAddress(cfg config) (commandResult, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var all commandResult
	exists, r, e := gcloudResourceExists(ctx, "compute", "addresses", "describe", addressName, "--project="+cfg.Project, "--region="+cfg.region())
	all = mergeResult(all, r)
	if e != nil {
		return all, "", e
	}
	if !exists {
		r, e = run(ctx, "gcloud", "compute", "addresses", "create", addressName, "--project="+cfg.Project, "--region="+cfg.region(), "--network-tier=PREMIUM", "--quiet")
		all = mergeResult(all, r)
		if e != nil {
			return all, "", e
		}
	}

	addressResult, err := run(ctx, "gcloud", "compute", "addresses", "describe", addressName,
		"--project="+cfg.Project, "--region="+cfg.region(), "--format=json")
	all = mergeResult(all, addressResult)
	if err != nil {
		return all, "", err
	}
	var address struct {
		Address string   `json:"address"`
		Users   []string `json:"users"`
	}
	if err = json.Unmarshal([]byte(addressResult.Stdout), &address); err != nil {
		return all, "", fmt.Errorf("decode static IP: %w", err)
	}
	ip := strings.TrimSpace(address.Address)
	if ip == "" {
		return all, "", errors.New("static IP is missing")
	}

	instanceResult, instanceErr := run(ctx, "gcloud", "compute", "instances", "describe", vmName,
		"--project="+cfg.Project, "--zone="+cfg.zone(), "--format=json(networkInterfaces)")
	if instanceErr != nil {
		if looksNotFound(usefulOutput(instanceResult)) {
			return all, ip, nil
		}
		return mergeResult(all, instanceResult), ip, instanceErr
	}
	all = mergeResult(all, instanceResult)
	var instance struct {
		NetworkInterfaces []struct {
			Name          string `json:"name"`
			AccessConfigs []struct {
				Name  string `json:"name"`
				NatIP string `json:"natIP"`
			} `json:"accessConfigs"`
		} `json:"networkInterfaces"`
	}
	if err = json.Unmarshal([]byte(instanceResult.Stdout), &instance); err != nil {
		return all, ip, fmt.Errorf("decode VM network: %w", err)
	}
	if len(instance.NetworkInterfaces) == 0 {
		return all, ip, errors.New("VM has no network interface")
	}

	nic := instance.NetworkInterfaces[0]
	nicName := nic.Name
	if nicName == "" {
		nicName = "nic0"
	}
	accessName, currentIP := "External NAT", ""
	if len(nic.AccessConfigs) > 0 {
		if nic.AccessConfigs[0].Name != "" {
			accessName = nic.AccessConfigs[0].Name
		}
		currentIP = nic.AccessConfigs[0].NatIP
	}
	if currentIP == ip {
		return all, ip, nil
	}

	for _, user := range address.Users {
		if user != "" && !strings.HasSuffix(user, "/instances/"+vmName) {
			return all, ip, fmt.Errorf("static IP %s is already attached to another resource", ip)
		}
	}

	hadAccess := len(nic.AccessConfigs) > 0
	if hadAccess {
		removed, removeErr := run(ctx, "gcloud", "compute", "instances", "delete-access-config", vmName,
			"--project="+cfg.Project, "--zone="+cfg.zone(), "--network-interface="+nicName, "--access-config-name="+accessName, "--quiet")
		all = mergeResult(all, removed)
		if removeErr != nil {
			return all, ip, removeErr
		}
	}

	assigned, assignErr := run(ctx, "gcloud", "compute", "instances", "add-access-config", vmName,
		"--project="+cfg.Project, "--zone="+cfg.zone(), "--network-interface="+nicName, "--access-config-name="+accessName,
		"--address="+ip, "--network-tier=PREMIUM", "--quiet")
	all = mergeResult(all, assigned)
	if assignErr == nil {
		return all, ip, nil
	}

	if hadAccess {
		rollback, rollbackErr := run(ctx, "gcloud", "compute", "instances", "add-access-config", vmName,
			"--project="+cfg.Project, "--zone="+cfg.zone(), "--network-interface="+nicName, "--access-config-name="+accessName,
			"--network-tier=PREMIUM", "--quiet")
		all = mergeResult(all, rollback)
		if rollbackErr != nil {
			return all, ip, fmt.Errorf("assign static IP %s: %v; restore previous external access: %w", ip, assignErr, rollbackErr)
		}
	}
	return all, ip, fmt.Errorf("assign static IP %s: %w", ip, assignErr)
}

func ensureVM(cfg config) (commandResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	exists, r, err := gcloudResourceExists(ctx, "compute", "instances", "describe", vmName, "--project="+cfg.Project, "--zone="+cfg.zone())
	if err != nil {
		return r, err
	}
	if exists {
		return run(ctx, "gcloud", "compute", "instances", "describe", vmName, "--project="+cfg.Project, "--zone="+cfg.zone(), "--format=value(status)")
	}
	return run(ctx, "gcloud", "compute", "instances", "create", vmName,
		"--project="+cfg.Project, "--zone="+cfg.zone(), "--machine-type=e2-micro", "--image-family=debian-13", "--image-project=debian-cloud",
		"--boot-disk-size=30GB", "--boot-disk-type=pd-standard", "--subnet="+subnetName, "--address="+addressName, "--network-tier=PREMIUM",
		"--tags="+networkTag, "--no-service-account", "--no-scopes", "--no-deletion-protection", "--quiet")
}

func renameSiteCmd(cfg config, name, domain string) tea.Cmd {
	return func() tea.Msg {
		r, err := runTimeout(60*time.Second, "gcloud", "projects", "update", cfg.Project, "--name="+name, "--quiet")
		if err == nil {
			oldDomain := cfg.domainFor(cfg.Account)
			cfg.setSite(cfg.Account, name, domain)
			if domain != oldDomain {
				cfg.setHTTPSDeferred(cfg.Account, false)
			}
			err = saveConfig(cfg)
			if err == nil {
				web, webErr := setupWeb(cfg)
				r = mergeResult(r, web)
				err = webErr
			}
		}
		return renameDoneMsg{cfg, usefulOutput(r), err}
	}
}

func (googleProvider) serverStatus(cfg config) (commandResult, error) {
	return runTimeout(30*time.Second, "gcloud", "compute", "instances", "describe", vmName,
		"--project="+cfg.Project, "--zone="+cfg.zone(), "--format=value(status)")
}

func (googleProvider) power(cfg config, action string) (commandResult, error) {
	return runTimeout(3*time.Minute, "gcloud", "compute", "instances", action, vmName, "--project="+cfg.Project, "--zone="+cfg.zone(), "--quiet")
}

func (googleProvider) removeVM(cfg config) (commandResult, error) {
	return runTimeout(4*time.Minute, "gcloud", "compute", "instances", "delete", vmName,
		"--project="+cfg.Project, "--zone="+cfg.zone(), "--delete-disks=all", "--quiet")
}

func lifecycleCmd(name string, cfg config, action string) tea.Cmd {
	return func() tea.Msg {
		r, e := cfg.provider.power(cfg, action)
		return actionDoneMsg{name, cfg, usefulOutput(r), e}
	}
}

func rebuildCmd(cfg config, billingID string) tea.Cmd {
	return func() tea.Msg {
		var all commandResult
		statusResult, err := cfg.provider.serverStatus(cfg)
		all = mergeResult(all, statusResult)
		if err != nil {
			if looksNotFound(usefulOutput(statusResult)) {
				return rebuildReadyMsg{cfg, billingID}
			}
			return actionDoneMsg{"Rebuild", cfg, usefulOutput(all), err}
		}

		status := strings.ToUpper(firstLine(statusResult.Stdout))
		started := false
		switch status {
		case "RUNNING":
		case "TERMINATED", "STOPPED":
			start, startErr := cfg.provider.power(cfg, "start")
			all = mergeResult(all, start)
			if startErr != nil {
				return actionDoneMsg{"Rebuild", cfg, usefulOutput(all), startErr}
			}
			started = true
			ssh, sshErr := waitForSSH(cfg)
			all = mergeResult(all, ssh)
			if sshErr != nil {
				_, _ = cfg.provider.power(cfg, "stop")
				return actionDoneMsg{"Rebuild", cfg, usefulOutput(all), fmt.Errorf("cannot back up before rebuild: %w", sshErr)}
			}
		default:
			return actionDoneMsg{"Rebuild", cfg, usefulOutput(all), fmt.Errorf("VM is %s; retry rebuild when it is running or stopped", status)}
		}

		// Never remove a disk after backing up to a different repository than
		// the one the replacement server will restore from.
		backupScript := "test -n " + shellQuote(cfg.Repo) + " && test \"$(git -C /website/app remote get-url origin)\" = " + shellQuote("git@github.com:"+cfg.Repo+".git") + " && /usr/local/bin/backup-web"
		backup, backupErr := runRemoteBash(cfg, 10*time.Minute, backupScript)
		all = mergeResult(all, backup)
		if backupErr != nil {
			if started {
				stop, _ := cfg.provider.power(cfg, "stop")
				all = mergeResult(all, stop)
			}
			return actionDoneMsg{"Rebuild", cfg, usefulOutput(all), fmt.Errorf("pre-rebuild backup failed: %w", backupErr)}
		}

		deleted, deleteErr := cfg.provider.removeVM(cfg)
		all = mergeResult(all, deleted)
		if deleteErr != nil {
			if started {
				stop, _ := cfg.provider.power(cfg, "stop")
				all = mergeResult(all, stop)
			}
			return actionDoneMsg{"Rebuild", cfg, usefulOutput(all), deleteErr}
		}
		return rebuildReadyMsg{cfg, billingID}
	}
}

func destroyCmd(cfg config, releaseIP bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		var all commandResult
		r, e := cfg.provider.removeVM(cfg)
		all = mergeResult(all, r)
		if e != nil && !looksNotFound(usefulOutput(r)) {
			return actionDoneMsg{"Destroy", cfg, usefulOutput(all), e}
		}
		if _, google := cfg.provider.(googleProvider); google && releaseIP {
			r, e = run(ctx, "gcloud", "compute", "addresses", "delete", addressName, "--project="+cfg.Project, "--region="+cfg.region(), "--quiet")
			all = mergeResult(all, r)
			if e != nil && !looksNotFound(usefulOutput(r)) {
				return actionDoneMsg{"Destroy", cfg, usefulOutput(all), e}
			}
		}
		cfg.setDisabled(cfg.Account, true)
		if e = saveConfig(cfg); e != nil {
			return actionDoneMsg{"Destroy", cfg, usefulOutput(all), e}
		}
		return actionDoneMsg{"Destroy", cfg, usefulOutput(all), nil}
	}
}

func runTimeout(timeout time.Duration, name string, args ...string) (commandResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	r, err := run(ctx, name, args...)
	if ctx.Err() != nil {
		msg := fmt.Sprintf("timed out after %s", timeout)
		if r.Stderr != "" {
			r.Stderr += "\n"
		}
		r.Stderr += "ERROR: " + msg
		return r, errors.New(msg)
	}
	return r, err
}

func run(ctx context.Context, name string, args ...string) (commandResult, error) {
	return runExec(exec.CommandContext(ctx, name, args...))
}

func runExec(cmd *exec.Cmd) (commandResult, error) {
	var out, errout bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errout
	err := cmd.Run()
	r := commandResult{strings.TrimSpace(out.String()), strings.TrimSpace(errout.String()), shellDisplay(cmd.Args)}
	if err != nil && r.Stderr == "" {
		r.Stderr = err.Error()
	}
	return r, err
}
