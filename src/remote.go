package main

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

func waitForSSH(cfg config) (commandResult, error) {
	var last commandResult
	var err error
	for i := 0; i < 30; i++ {
		last, err = cfg.provider.runSSH(cfg, 15*time.Second, "echo CLOUD_OK")
		if err == nil && strings.Contains(last.Stdout, "CLOUD_OK") {
			return last, nil
		}
		time.Sleep(3 * time.Second)
	}
	if err == nil {
		err = errors.New("SSH not ready")
	}
	return last, err
}

func runRemoteScript(cfg config, timeout time.Duration, script string) (commandResult, error) {
	f, err := os.CreateTemp("", "cloud-script-*.sh")
	if err != nil {
		return commandResult{}, err
	}
	local := f.Name()
	defer os.Remove(local)
	if _, err = f.WriteString(script); err != nil {
		_ = f.Close()
		return commandResult{}, err
	}
	if err = f.Close(); err != nil {
		return commandResult{}, err
	}

	remote := "/tmp/cloud-script-" + randomHex(10) + ".sh"
	copied, err := cfg.provider.upload(cfg, local, remote)
	if err != nil {
		return copied, err
	}
	command := "trap " + shellQuote("rm -f "+remote) + " EXIT; sudo -n bash " + shellQuote(remote)
	executed, err := cfg.provider.runSSH(cfg, timeout, command)
	return mergeResult(copied, executed), err
}

func runRemoteBash(cfg config, timeout time.Duration, script string) (commandResult, error) {
	return cfg.provider.runSSH(cfg, timeout, "sudo -n bash -c "+shellQuote(script))
}

func interactiveSSH(cfg config, command string) (*exec.Cmd, error) {
	ssh, err := exec.LookPath("ssh")
	if err != nil {
		return nil, errors.New("OpenSSH client not found in PATH")
	}
	args, err := cfg.provider.interactiveSSHArgs(cfg)
	if err != nil {
		return nil, err
	}
	if p, ok := cfg.provider.(incusProvider); ok {
		command = p.guest(command)
	}
	if command != "" {
		args = append(args, command)
	}
	return exec.Command(ssh, append([]string{"-tt"}, args...)...), nil
}
