package main

type stepName string

const (
	stepProject stepName = "Project"
	stepBilling stepName = "Billing"
	stepCompute stepName = "Compute"
	stepNetwork stepName = "Network"
	stepAddress stepName = "Static IP"
	stepVM      stepName = "VM"
	stepSSH     stepName = "SSH"
	stepSystem  stepName = "System"
	stepPi      stepName = "Pi"
	stepGitHub  stepName = "GitHub"
	stepWeb     stepName = "Web"
	stepDNS     stepName = "DNS"
	stepHTTPS   stepName = "HTTPS"
	stepVerify  stepName = "Ready"
)

type provisionStep struct {
	Name   stepName
	Ready  bool // Last probe, used only to choose where to resume.
	State  int  // 0 pending, 1 running, 2 done, 3 failed
	Detail string
}

type provisionPlan []provisionStep

func (googleProvider) infrastructure(s cloudState) provisionPlan {
	return provisionPlan{
		{Name: stepProject, Ready: s.ProjectOK},
		{Name: stepBilling, Ready: true},
		{Name: stepCompute, Ready: true},
		{Name: stepNetwork, Ready: true},
		{Name: stepAddress, Ready: s.StaticIP != "" && (!s.VMExists || s.Instance.ip() == s.StaticIP)},
		{Name: stepVM, Ready: s.VMExists},
	}
}

func setupPlan(s cloudState, cfg config) provisionPlan {
	plan := cfg.provider.infrastructure(s)
	plan = append(plan,
		provisionStep{Name: stepSSH, Ready: s.SSHReady},
		provisionStep{Name: stepSystem, Ready: s.SystemReady},
		provisionStep{Name: stepPi, Ready: s.PiReady},
		provisionStep{Name: stepGitHub, Ready: s.GitHubReady},
		provisionStep{Name: stepWeb, Ready: s.WebInstalled},
	)
	if cfg.domainFor(s.Account) != "" {
		deferred := cfg.httpsDeferredFor(s.Account)
		plan = append(plan,
			provisionStep{Name: stepDNS, Ready: deferred || s.DNSReady},
			provisionStep{Name: stepHTTPS, Ready: deferred || s.HTTPSReady},
		)
	}
	return append(plan, provisionStep{Name: stepVerify, Ready: s.VerifyReady})
}

func (p provisionPlan) index(name stepName) int {
	for i, step := range p {
		if step.Name == name {
			return i
		}
	}
	panic("missing setup step: " + string(name))
}

func (p provisionPlan) firstMissing() int {
	for i, step := range p {
		if !step.Ready {
			return i
		}
	}
	return -1
}
