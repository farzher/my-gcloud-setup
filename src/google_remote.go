package main

import (
	"errors"
	"fmt"
	"time"
)

func (googleProvider) publicIP(cfg config) (string, commandResult, error) {
	if cfg.Project == "" {
		return "", commandResult{}, errors.New("project is not set")
	}
	r, err := runTimeout(30*time.Second, "gcloud", "compute", "addresses", "describe", addressName,
		"--project="+cfg.Project, "--region="+cfg.region(), "--format=value(address)")
	return firstLine(r.Stdout), r, err
}

func (googleProvider) runSSH(cfg config, timeout time.Duration, command string) (commandResult, error) {
	if cfg.Project == "" {
		return commandResult{}, errors.New("project is not set")
	}
	return runTimeout(timeout, "gcloud", "compute", "ssh", vmName,
		"--project="+cfg.Project, "--zone="+cfg.zone(), "--command="+command, "--quiet")
}

func (googleProvider) upload(cfg config, local, remote string) (commandResult, error) {
	return runTimeout(2*time.Minute, "gcloud", "compute", "scp", local, vmName+":"+remote,
		"--project="+cfg.Project, "--zone="+cfg.zone(), "--quiet")
}

func (googleProvider) interactiveSSHArgs(cfg config) ([]string, error) {
	r, err := runTimeout(90*time.Second, "gcloud", "compute", "config-ssh", "--project="+cfg.Project, "--quiet")
	if err != nil {
		return nil, fmt.Errorf("prepare SSH config: %w\n%s", err, usefulOutput(r))
	}
	return []string{vmName + "." + cfg.zone() + "." + cfg.Project}, nil
}
