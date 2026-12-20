package main

import (
	tea "charm.land/bubbletea/v2"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

func scanExistingVMs(ctx context.Context, managedProject, managedZone string) ([]existingVM, int) {
	r, err := run(ctx, "gcloud", "projects", "list", "--filter=lifecycleState:ACTIVE", "--format=value(projectId)")
	if err != nil {
		return nil, 0
	}
	projects := uniqueLines(r.Stdout)
	type result struct{ v []existingVM }
	out := make(chan result, len(projects))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for _, project := range projects {
		project := project
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			r, e := run(ctx, "gcloud", "compute", "instances", "list", "--project="+project, "--format=value(name,zone.basename(),status)")
			if e != nil {
				return
			}
			var found []existingVM
			for _, line := range nonEmptyLines(r.Stdout) {
				f := strings.Fields(line)
				if len(f) == 0 {
					continue
				}
				if project == managedProject && f[0] == vmName && len(f) > 1 && f[1] == managedZone {
					continue
				}
				v := existingVM{Project: project, Name: f[0]}
				if len(f) > 1 {
					v.Zone = f[1]
				}
				if len(f) > 2 {
					v.Status = f[2]
				}
				found = append(found, v)
			}
			if len(found) > 0 {
				select {
				case out <- result{found}:
				case <-ctx.Done():
				}
			}
		}()
	}
	go func() { wg.Wait(); close(out) }()
	var all []existingVM
	for r := range out {
		all = append(all, r.v...)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Project == all[j].Project {
			return all[i].Name < all[j].Name
		}
		return all[i].Project < all[j].Project
	})
	count := len(all)
	if len(all) > 3 {
		all = all[:3]
	}
	return all, count
}

func (m model) runCurrentStep() tea.Cmd {
	index := m.stepIndex
	name := m.steps[index].Name
	cfg, billingID := m.cfg, m.billingID
	return func() tea.Msg {
		if index == 0 {
			if r, err := ensureGitHubLogin(); err != nil {
				return stepDoneMsg{index, cfg, "", usefulOutput(r), r.Command, err}
			}
		}
		newCfg, detail, r, err := runProvisionStep(name, cfg, billingID)
		return stepDoneMsg{index, newCfg, detail, usefulOutput(r), r.Command, err}
	}
}

func (googleProvider) runInfrastructureStep(name stepName, cfg config, billingID string) (config, string, commandResult, error) {
	var zero commandResult
	switch name {
	case stepProject:
		return ensureProject(cfg)
	case stepBilling:
		if cfg.Project == "" || billingID == "" {
			return cfg, "", zero, errors.New("billing is not selected")
		}
		r, err := runTimeout(90*time.Second, "gcloud", "billing", "projects", "link", cfg.Project, "--billing-account="+billingID, "--quiet")
		return cfg, "", r, err
	case stepCompute:
		r, err := runTimeout(3*time.Minute, "gcloud", "services", "enable", "compute.googleapis.com", "--project="+cfg.Project, "--quiet")
		return cfg, "", r, err
	case stepNetwork:
		r, err := ensureNetwork(cfg)
		return cfg, "", r, err
	case stepAddress:
		r, ip, err := ensureAddress(cfg)
		return cfg, ip, r, err
	case stepVM:
		r, err := ensureVM(cfg)
		return cfg, "e2-micro", r, err
	default:
		return cfg, "", zero, fmt.Errorf("unknown Google setup step %q", name)
	}
}

func runProvisionStep(name stepName, cfg config, billingID string) (config, string, commandResult, error) {
	switch name {
	case stepSSH:
		r, err := waitForSSH(cfg)
		return cfg, "", r, err
	case stepSystem:
		r, err := setupSystem(cfg)
		return cfg, cfg.provider.memory().swapLabel, r, err
	case stepPi:
		r, err := installPi(cfg)
		return cfg, chatGPTModel + " · " + chatGPTEffort, r, err
	case stepGitHub:
		newCfg, r, err := ensureGitHub(cfg)
		return newCfg, newCfg.Repo, r, err
	case stepWeb:
		r, err := setupWeb(cfg)
		return cfg, "Node · Postgres · systemd · Nginx", r, err
	case stepDNS:
		r, err := ensureDNS(cfg)
		return cfg, cfg.domainFor(cfg.Account), r, err
	case stepHTTPS:
		r, err := ensureHTTPS(cfg)
		return cfg, cfg.domainFor(cfg.Account), r, err
	case stepVerify:
		r, err := verifyServer(cfg)
		return cfg, "ready", r, err
	default:
		return cfg.provider.runInfrastructureStep(name, cfg, billingID)
	}
}

func projectLabelsManaged(labels map[string]string, account string) bool {
	return labels["cloud-charm"] == "managed" && labels["cloud_account"] == accountHash(account)
}

func requireManagedProject(cfg config) (commandResult, error) {
	if cfg.Project == "" {
		return commandResult{}, errors.New("project is not set")
	}
	if cfg.Account == "" {
		return commandResult{}, errors.New("Google account is not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	r, err := run(ctx, "gcloud", "projects", "describe", cfg.Project, "--format=json(projectId,labels)")
	if err != nil {
		return r, err
	}
	var project struct {
		ProjectID string            `json:"projectId"`
		Labels    map[string]string `json:"labels"`
	}
	if err := json.Unmarshal([]byte(r.Stdout), &project); err != nil {
		return r, fmt.Errorf("decode project metadata: %w", err)
	}
	if project.ProjectID == "" || !projectLabelsManaged(project.Labels, cfg.Account) {
		return r, fmt.Errorf("project %s is not managed by cloud; refusing to modify it", cfg.Project)
	}
	return r, nil
}

func ensureProject(cfg config) (config, string, commandResult, error) {
	if cfg.Project != "" {
		r, err := requireManagedProject(cfg)
		if err == nil {
			o, oe := ensureProjectEditor(cfg.Project)
			return cfg, cfg.Project, mergeResult(r, o), oe
		}
		if !looksNotFound(usefulOutput(r)) {
			return cfg, "", r, err
		}
		delete(cfg.Projects, cfg.Account)
		cfg.Project = ""
		if err = saveConfig(cfg); err != nil {
			return cfg, "", r, err
		}
	}
	name := cfg.nameFor(cfg.Account)
	if name == "" {
		name = "Cloud server"
	}
	label := accountHash(cfg.Account)
	var last commandResult
	var lastErr error
	for i := 0; i < 5; i++ {
		id := "cloud-" + randomHex(5)
		r, err := runTimeout(90*time.Second, "gcloud", "projects", "create", id, "--name="+name, "--labels=cloud-charm=managed,cloud_account="+label, "--quiet")
		last, lastErr = r, err
		if err == nil {
			cfg.setProject(cfg.Account, id)
			cfg.setDisabled(cfg.Account, false)
			if err = saveConfig(cfg); err != nil {
				return cfg, "", r, err
			}
			o, oe := ensureProjectEditor(id)
			r = mergeResult(r, o)
			if oe != nil {
				return cfg, "", r, oe
			}
			return cfg, id, r, nil
		}
	}
	return cfg, "", last, fmt.Errorf("project create failed: %w", lastErr)
}

func projectEditor(ctx context.Context, project, email string) (bool, error) {
	r, err := run(ctx, "gcloud", "projects", "get-iam-policy", project,
		"--flatten=bindings[].members", "--filter=bindings.role:roles/editor AND bindings.members:user:"+email, "--format=value(bindings.members)")
	return strings.Contains(r.Stdout, "user:"+email), err
}

func ensureProjectEditor(project string) (commandResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ok, err := projectEditor(ctx, project, adminEmail)
	if err != nil {
		return commandResult{}, err
	}
	if ok {
		return commandResult{}, nil
	}

	var last commandResult
	for i := 0; i < 6; i++ {
		last, err = runTimeout(30*time.Second, "gcloud", "projects", "add-iam-policy-binding", project,
			"--member=user:"+adminEmail, "--role=roles/editor", "--condition=None", "--quiet")
		if err == nil {
			return last, nil
		}
		time.Sleep(2 * time.Second)
	}
	return last, err
}
