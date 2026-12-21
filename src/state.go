package main

import (
	tea "charm.land/bubbletea/v2"
	"errors"
	"strings"
)

type config struct {
	provider      cloudProvider
	Projects      map[string]string `json:"projects,omitempty"`
	Names         map[string]string `json:"names,omitempty"`
	Domains       map[string]string `json:"domains,omitempty"`
	HTTPSDeferred map[string]bool   `json:"https_deferred,omitempty"`
	Billing       map[string]string `json:"billing,omitempty"`
	Regions       map[string]string `json:"regions,omitempty"`
	Repos         map[string]string `json:"repos,omitempty"`
	Disabled      map[string]bool   `json:"disabled,omitempty"`
	Account       string            `json:"-"`
	Project       string            `json:"-"`
	Repo          string            `json:"-"`
}

func (c config) projectFor(account string) string { return c.Projects[account] }

func (c config) nameFor(account string) string { return c.Names[account] }

func (c config) domainFor(account string) string { return c.Domains[account] }

func (c config) httpsDeferredFor(account string) bool { return c.HTTPSDeferred[account] }

func (c config) billingFor(account string) string { return c.Billing[account] }

func (c config) regionFor(account string) string { return c.Regions[account] }

func (c config) region() string { return c.regionFor(c.Account) }

func (c config) zone() string { return zoneForRegion(c.region()) }

func (c config) repoFor(account string) string { return c.Repos[account] }

func (c config) disabledFor(account string) bool { return c.Disabled[account] }

func (c *config) setProject(account, value string) {
	if c.Projects == nil {
		c.Projects = map[string]string{}
	}
	c.Projects[account], c.Account, c.Project = value, account, value
}

func (c *config) setSite(account, name, domain string) {
	if c.Names == nil {
		c.Names = map[string]string{}
	}
	if c.Domains == nil {
		c.Domains = map[string]string{}
	}
	c.Names[account], c.Domains[account] = name, domain
}

func (c *config) setDomain(account, value string) {
	if c.Domains == nil {
		c.Domains = map[string]string{}
	}
	c.Domains[account] = value
}

func (c *config) setHTTPSDeferred(account string, value bool) {
	if c.HTTPSDeferred == nil {
		c.HTTPSDeferred = map[string]bool{}
	}
	if value {
		c.HTTPSDeferred[account] = true
	} else {
		delete(c.HTTPSDeferred, account)
	}
}

func (c *config) setBilling(account, value string) {
	if c.Billing == nil {
		c.Billing = map[string]string{}
	}
	c.Billing[account] = value
}

func (c *config) setRegion(account, value string) {
	if c.Regions == nil {
		c.Regions = map[string]string{}
	}
	c.Regions[account] = value
}

func (c *config) setRepo(account, value string) {
	if c.Repos == nil {
		c.Repos = map[string]string{}
	}
	c.Repos[account], c.Repo = value, value
}

func (c *config) setDisabled(account string, value bool) {
	if c.Disabled == nil {
		c.Disabled = map[string]bool{}
	}
	if value {
		c.Disabled[account] = true
	} else {
		delete(c.Disabled, account)
	}
}

type billingAccount struct {
	Name        string `json:"name"`
	DisplayName string `json:"displayName"`
}

func (b billingAccount) id() string { return strings.TrimPrefix(b.Name, "billingAccounts/") }

func billingHas(items []billingAccount, id string) bool {
	for _, b := range items {
		if b.id() == id {
			return true
		}
	}
	return false
}

type instanceInfo struct {
	ID          string `json:"-"`
	Status      string `json:"status"`
	MachineType string `json:"machineType"`
	Disks       []struct {
		Boot   bool   `json:"boot"`
		Source string `json:"source"`
	} `json:"disks"`
	NetworkInterfaces []struct {
		AccessConfigs []struct {
			NatIP string `json:"natIP"`
		} `json:"accessConfigs"`
	} `json:"networkInterfaces"`
}

func (i instanceInfo) ip() string {
	if len(i.NetworkInterfaces) == 0 || len(i.NetworkInterfaces[0].AccessConfigs) == 0 {
		return ""
	}
	return i.NetworkInterfaces[0].AccessConfigs[0].NatIP
}

type cloudState struct {
	Gcloud         bool
	Account        string
	Accounts       []string
	Billing        []billingAccount
	ManagedProject string
	ProjectOK      bool
	VMExists       bool
	Instance       instanceInfo
	StaticIP       string
	SSHReady       bool
	SystemReady    bool
	PiReady        bool
	GitHubReady    bool
	WebInstalled   bool
	WebReady       bool
	DNSReady       bool
	HTTPSReady     bool
	VerifyReady    bool
	BackupTime     string
	CostWarnings   []string
}

type serviceState struct {
	SSHReady     bool
	SystemReady  bool
	PiReady      bool
	GitHubReady  bool
	WebInstalled bool
	WebReady     bool
	DNSReady     bool
	HTTPSReady   bool
	VerifyReady  bool
	BackupTime   string
	CostWarnings []string
}

type existingVM struct{ Project, Name, Zone, Status string }

type commandResult struct{ Stdout, Stderr, Command string }

var (
	errGitHubAuthRequired = errors.New("GitHub login required")
	errDNSRequired        = errors.New("DNS record required")
)

type detectedMsg struct {
	state cloudState
	err   error
}

type fullDetectedMsg struct {
	oracleSize oracleSize
	account    string
	state      cloudState
	err        error
}

type servicesDetectedMsg struct {
	account    string
	instanceID string
	state      serviceState
	err        error
}

func (m model) checkSession() tea.Cmd {
	if m.providerChoice.usesOracle() {
		account := m.oracleAccount
		return func() tea.Msg { return checkOracleSession(account) }
	}
	return func() tea.Msg {
		s, err := detectSession()
		return detectedMsg{s, err}
	}
}

func fullDetectCmd(cfg config, account string, accounts []string) tea.Cmd {
	return func() tea.Msg {
		if p, ok := cfg.provider.(oracleProvider); ok {
			p.size = a1Any
			inventory, err := p.inspect()
			if inventory.vm.ID == "" && len(inventory.eligibleDomains[a1Standard]) > 0 {
				inventory.size = a1Standard
			}
			return fullDetectedMsg{account: account, state: inventory.cloudState(p.oracleClient), oracleSize: inventory.size, err: err}
		}
		s, err := detectCloud(cfg, account, accounts)
		return fullDetectedMsg{account: account, state: s, err: err}
	}
}

func servicesDetectCmd(cfg config, base cloudState) tea.Cmd {
	return func() tea.Msg {
		s, err := detectServices(cfg, base)
		return servicesDetectedMsg{account: base.Account, instanceID: base.Instance.ID, state: s, err: err}
	}
}
