package main

import "fmt"

// Never act on a replacement VM or a stale target from another login.
func (p oracleProvider) currentVM(cfg config) (oracleInstance, error) {
	s, err := p.currentInventory(cfg)
	return s.vm, err
}

func (p oracleProvider) currentInventory(cfg config) (oracleInventory, error) {
	if p.instanceID == "" || cfg.Account != p.account() || cfg.region() != p.region {
		return oracleInventory{}, fmt.Errorf("refresh the Oracle session before managing this server")
	}
	s, err := p.preflight()
	if err != nil {
		return oracleInventory{}, err
	}
	if s.vm.ID != p.instanceID || s.ip != p.ip {
		return oracleInventory{}, fmt.Errorf("Oracle instance or address changed; refresh before continuing")
	}
	return s, nil
}

func (p oracleProvider) serverStatus(cfg config) (commandResult, error) {
	vm, err := p.currentVM(cfg)
	return commandResult{Stdout: vm.State}, err
}

func (p oracleProvider) power(cfg config, action string) (commandResult, error) {
	vm, err := p.currentVM(cfg)
	if err != nil {
		return commandResult{}, err
	}
	var verb, target string
	switch {
	case action == "start" && vm.State == "STOPPED":
		verb, target = "START", "RUNNING"
	case action == "stop" && vm.State == "RUNNING":
		verb, target = "SOFTSTOP", "STOPPED"
	case action == "reset" && vm.State == "RUNNING":
		verb, target = "SOFTRESET", "RUNNING"
	default:
		return commandResult{}, fmt.Errorf("cannot %s a %s Oracle instance; refresh server status", action, vm.State)
	}
	return commandResult{}, p.call(nil, "compute", "instance", "action", "--instance-id", vm.ID, "--action", verb, "--wait-for-state", target)
}

func (p oracleProvider) resize(cfg config) error {
	vm, err := p.currentVM(cfg)
	if err != nil {
		return err
	}
	if vm.State != "RUNNING" && vm.State != "STOPPED" {
		return fmt.Errorf("cannot resize a %s instance; refresh server status", vm.State)
	}

	target := p.oracleClient
	target.size = a1Standard
	if p.size == a1Standard {
		target.size = a1Enhanced
	}
	cpus, memory := target.resources()
	if p.size != a1Enhanced {
		// The existing VM already consumes part of each domain quota.
		usedCPUs, usedMemory := p.resources()
		for _, q := range []struct {
			limit       string
			used, extra int
		}{
			{"standard-a1-core-count", usedCPUs, cpus - usedCPUs},
			{"standard-a1-memory-count", usedMemory, memory - usedMemory},
		} {
			room, err := p.quotaRoom("compute", q.limit, vm.Domain, q.used)
			if err != nil {
				return err
			}
			if room < float64(q.extra) {
				return fmt.Errorf("insufficient %s quota for resize", q.limit)
			}
		}
	}

	var updated oracleInstance
	if err := p.call(&updated, "compute", "instance", "update", "--instance-id", vm.ID,
		"--shape", oracleShape, "--shape-config", target.shapeConfig(), "--force",
		"--wait-for-state", vm.State); err != nil {
		return err
	}
	if updated.ID != vm.ID || updated.State != vm.State || updated.Shape != oracleShape ||
		updated.Size.CPUs != float64(cpus) || updated.Size.Memory != float64(memory) {
		return fmt.Errorf("cannot verify the resized instance; refresh before retrying")
	}
	return nil
}

func (p oracleProvider) removeVM(cfg config) (commandResult, error) {
	vm, err := p.currentVM(cfg)
	if err != nil {
		return commandResult{}, err
	}
	return commandResult{}, p.call(nil, "compute", "instance", "terminate", "--instance-id", vm.ID, "--preserve-boot-volume", "false", "--preserve-data-volumes-created-at-launch", "true", "--force", "--wait-for-state", "SUCCEEDED")
}
