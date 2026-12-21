package main

import (
	tea "charm.land/bubbletea/v2"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case friendResult:
		return m.friendDone(msg)
	case tea.WindowSizeMsg:
		m.width, m.height, m.page = msg.Width, msg.Height, 0
		return m, nil
	case tea.PasteMsg:
		text := strings.TrimSpace(msg.Content)
		if m.screen == screenFriends {
			f := &m.friends
			if f.editing {
				f.input, f.cursor, _ = insertSingleLine(f.input, f.cursor, text, 320)
			}
			return m, nil
		}
		if m.oracleShare != nil && m.oracleShare.public != "" && !m.busy {
			return m.pasteOracleShare(text)
		}
		if m.regionPicker != nil {
			p := m.regionPicker
			p.query, p.cursor, _ = insertSingleLine(p.query, p.cursor, text, 32)
			p.pos = 0
		} else if (m.oracleSetupRegion != "" || m.oracleShare != nil) && !m.busy {
			m.oracleLabel, m.oracleCursor, _ = insertSingleLine(m.oracleLabel, m.oracleCursor, text, 24)
		} else if p := m.portPrompt; p != nil {
			p.value, p.cursor, _ = insertSingleLine(p.value, p.cursor, text, 32)
		} else if m.editingDomain {
			var changed bool
			m.domainInput, m.domainCursor, changed = insertSingleLine(m.domainInput, m.domainCursor, text, 253)
			if changed {
				m.domainError = ""
			}
		} else if m.editingSite {
			var changed bool
			m.siteInput, m.siteCursor, changed = insertSingleLine(m.siteInput, m.siteCursor, text, 80)
			if changed {
				m.siteError = ""
			}
		}
		return m, nil
	case capacityDoneMsg:
		if msg.request == m.capacity {
			m.capacity = &msg.result
			if p, watching := m.watchingCapacity(); watching {
				if best, ok := msg.result.bestAvailable(p.size); ok && !msg.request.hosts[best] {
					return m, tea.Raw("\a")
				}
			}
		}
		return m, nil
	case tickMsg:
		m.frame++
		if c := m.capacity; c != nil && !c.nextCheck.IsZero() && !time.Time(msg).Before(c.nextCheck) {
			if p, watching := m.watchingCapacity(); watching {
				cmd := m.checkCapacity(p.oracleClient)
				return m, tea.Batch(tick(), cmd)
			}
		}
		if !m.retryAt.IsZero() && !time.Time(msg).Before(m.retryAt) && m.screen == screenServer && !m.busy && !m.refreshing {
			next, cmd := m.updateServer("r")
			return next, tea.Batch(tick(), cmd)
		}
		if m.screen == screenBilling && !m.busy && !m.refreshing && m.state.Account != "" && m.frame%40 == 0 {
			m.refreshing = true
			return m, tea.Batch(tick(), fullDetectCmd(m.cfg, m.state.Account, m.state.Accounts))
		}
		return m, tick()
	case oracleSession:
		if !m.providerChoice.usesOracle() {
			return m, nil
		}
		p, ok := m.cfg.provider.(oracleProvider)
		resuming := ok && m.refreshing && m.cloudLoaded && m.state.Account == msg.client.account() && p.region == msg.client.region
		m.refreshing = false
		m.busy, m.statusText, m.screen = false, "", screenAccount
		if msg.homeRegion == "" {
			m = m.oraclePicker()
			m.oracle = msg
			return m, nil
		}

		m.cfg.selectOracle(msg.client)
		if !resuming {
			m.resetAccountTransient()
			m.state = cloudState{Account: m.cfg.Account}
			p = oracleProvider{}
		}
		p.oracleClient = msg.client
		m.cfg.provider = p
		if m.providerChoice == chooseIncus {
			m.screen, m.busy, m.statusText = screenLoading, true, "Finding managed Oracle server"
			return m, func() tea.Msg {
				s, err := p.discoverHost()
				return fullDetectedMsg{account: p.account(), state: s.cloudState(p.oracleClient), err: err}
			}
		}
		m.screen, m.refreshing, m.autoRoute = screenServer, true, true
		return m, fullDetectCmd(m.cfg, m.cfg.Account, nil)
	case detectedMsg:
		if m.providerChoice != chooseGoogle {
			return m, nil
		}
		m.busy = false
		if msg.err != nil {
			m.refreshing = false
			if m.screen == screenLoading {
				m.screen = screenAccount
				m.statusText = ""
			}
			return m.showError(m.screen, msg.err, msg.err.Error())
		}

		oldAccount := m.state.Account
		accountChanged := oldAccount != msg.state.Account
		if accountChanged {
			m.state = msg.state
			m.resetAccountTransient()
			m.cloudLoaded = false
			m.servicesLoaded = false
			m.servicesRefreshing = false
		} else {
			m.state.Gcloud = msg.state.Gcloud
			m.state.Account = msg.state.Account
			m.state.Accounts = msg.state.Accounts
		}
		m.cfg.Account = m.state.Account
		m.cfg.Project = m.cfg.projectFor(m.state.Account)
		m.cfg.Repo = m.cfg.repoFor(m.state.Account)

		if !m.state.Gcloud {
			m.refreshing = false
			m.statusText = ""
			m.screen = screenNeedGcloud
			return m, nil
		}
		if m.state.Account == "" {
			m.refreshing = false
			m.statusText = ""
			m.screen = screenAccount
			m.accountPos = 0
			return m, nil
		}

		m.refreshing = true
		m.statusText = "Checking cloud"
		if m.screen == screenLoading {
			m.screen = screenServer
		}
		return m, fullDetectCmd(m.cfg, m.state.Account, m.state.Accounts)
	case fullDetectedMsg:
		if msg.account != m.state.Account {
			return m, nil
		}
		m.refreshing = false
		m.statusText = ""
		if msg.err != nil {
			m.lastErr, m.lastOutput = msg.err, msg.err.Error()
			if m.providerChoice.usesOracle() {
				m = m.oraclePicker()
				m.oracle.problem = msg.err.Error()
				return m, nil
			}
			if m.autoRoute {
				m.autoRoute = false
				return m.showError(m.screen, msg.err, msg.err.Error())
			}
			m.statusText = "Refresh failed"
			return m, nil
		}

		old := m.state
		oldServicesLoaded := m.servicesLoaded && old.Account == msg.account && old.Instance.ID == msg.state.Instance.ID
		m.state = msg.state
		if p, ok := m.cfg.provider.(oracleProvider); ok {
			p.instanceID, p.ip = m.state.Instance.ID, m.state.StaticIP
			p.size = msg.oracleSize
			m.cfg.provider = p
			if m.providerChoice == chooseIncus {
				return m.openFriends(p)
			}
			m.vmScanAccount = msg.account
			if m.screen == screenLoading {
				m.screen = screenServer
			}
		}
		if oldServicesLoaded {
			m.state.SSHReady = old.SSHReady
			m.state.SystemReady = old.SystemReady
			m.state.PiReady = old.PiReady
			m.state.GitHubReady = old.GitHubReady
			m.state.WebInstalled = old.WebInstalled
			m.state.WebReady = old.WebReady
			m.state.DNSReady = old.DNSReady
			m.state.HTTPSReady = old.HTTPSReady
			m.state.VerifyReady = old.VerifyReady
			m.state.BackupTime = old.BackupTime
			m.state.CostWarnings = old.CostWarnings
		}
		m.cloudLoaded = true
		m.cfg.Account = m.state.Account
		m.cfg.Project = m.cfg.projectFor(m.state.Account)
		m.cfg.Repo = m.cfg.repoFor(m.state.Account)
		if m.billingID == "" {
			remembered := m.cfg.billingFor(m.state.Account)
			if billingHas(m.state.Billing, remembered) {
				m.billingID = remembered
			}
		}
		if m.cfg.Project == "" && m.state.ManagedProject != "" {
			m.cfg.setProject(m.state.Account, m.state.ManagedProject)
			m.cfg.Project = m.state.ManagedProject
			if err := saveConfig(m.cfg); err != nil {
				return m.showError(m.screen, err, err.Error())
			}
		}
		if m.billingID != "" && !billingHas(m.state.Billing, m.billingID) {
			m.billingID, m.billingPos = "", 0
		}

		var cmds []tea.Cmd
		if p, ok := m.cfg.provider.(oracleProvider); ok && !m.state.VMExists {
			cmds = append(cmds, m.checkCapacity(p.oracleClient))
		}
		if m.state.VMExists {
			m.servicesRefreshing = true
			if !oldServicesLoaded {
				m.servicesLoaded = false
			}
			cmds = append(cmds, servicesDetectCmd(m.cfg, m.state))
		} else {
			m.servicesRefreshing = false
			m.servicesLoaded = true
		}
		m.syncMenu()

		if m.autoRoute {
			m.autoRoute = false
			if cmd := m.route(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		} else if m.screen == screenBilling && len(m.state.Billing) > 0 {
			if cmd := m.route(); cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
		if m.providerChoice == chooseGoogle && m.state.Account != "" && !m.vmScanBusy && m.vmScanAccount != m.state.Account && !m.state.VMExists {
			m.vmScanBusy = true
			cmds = append(cmds, scanVMsCmd(m.state.Account, m.cfg.Project, m.cfg.zone()))
		}
		if len(cmds) == 0 {
			return m, nil
		}
		return m, tea.Batch(cmds...)
	case servicesDetectedMsg:
		if msg.account != m.state.Account || msg.instanceID != m.state.Instance.ID {
			return m, nil
		}
		m.servicesRefreshing = false
		if len(m.steps) > 0 {
			// This probe predates the setup currently changing the server.
			return m, nil
		}
		if msg.err != nil {
			m.lastErr = msg.err
			m.lastOutput = msg.err.Error()
			m.statusText = "Service check failed · R retry"
			return m, nil
		}
		m.servicesLoaded = true
		m.state.SSHReady = msg.state.SSHReady
		m.state.SystemReady = msg.state.SystemReady
		m.state.PiReady = msg.state.PiReady
		m.state.GitHubReady = msg.state.GitHubReady
		m.state.WebInstalled = msg.state.WebInstalled
		m.state.WebReady = msg.state.WebReady
		m.state.DNSReady = msg.state.DNSReady
		m.state.HTTPSReady = msg.state.HTTPSReady
		m.state.VerifyReady = msg.state.VerifyReady
		m.state.BackupTime = msg.state.BackupTime
		m.state.CostWarnings = msg.state.CostWarnings
		m.syncMenu()
		return m, nil
	case vmScanMsg:
		if msg.account != m.state.Account {
			return m, nil
		}
		m.vmScanBusy = false
		m.vmScanAccount, m.otherVMs, m.otherVMCount = msg.account, msg.vms, msg.count
		return m, nil
	case stepDoneMsg:
		if msg.cfg.Account != m.cfg.Account || msg.index != m.stepIndex || msg.index < 0 || msg.index >= len(m.steps) {
			return m, nil
		}
		m.busy = false
		m.cfg = msg.cfg
		m.lastOutput, m.lastCommand = msg.output, msg.command
		if msg.err != nil {
			if errors.Is(msg.err, errGitHubAuthRequired) {
				m.steps[msg.index].State = 1
				m.statusText = "GitHub login"
				return m, githubAuthCmd()
			}
			if errors.Is(msg.err, errDNSRequired) && m.cfg.domainFor(m.state.Account) != "" {
				m.cfg.setHTTPSDeferred(m.state.Account, true)
				if err := saveConfig(m.cfg); err != nil {
					return m.showError(screenServer, err, err.Error())
				}
				return m.skipHTTPS("pending DNS")
			}
			m.steps[msg.index].State = 3
			if errors.Is(msg.err, errHostCapacity) && m.steps[msg.index].Name == stepVM {
				m.retryAt = time.Now().Add(capacityRetryInterval)
				m.steps[msg.index].Detail = "Waiting for A1 capacity"
				m.lastErr = msg.err
				return m, nil
			}
			detail := shortError(msg.err)
			for _, line := range nonEmptyLines(msg.output) {
				if strings.Contains(strings.ToUpper(line), "ERROR") {
					detail = shortError(errors.New(line))
					break
				}
			}
			m.steps[msg.index].Detail = detail
			m.lastErr = msg.err
			return m, nil
		}
		if p, ok := m.cfg.provider.(oracleProvider); ok && m.steps[msg.index].Name == stepVM {
			// stepVM returns only after verifying this running instance and its address.
			m.state.VMExists, m.state.StaticIP = true, p.ip
			m.state.Instance = instanceInfo{ID: p.instanceID, Status: "RUNNING", MachineType: oracleShape}
		}
		m.steps[msg.index].State = 2
		m.steps[msg.index].Detail = msg.detail
		m.stepIndex = msg.index + 1
		if m.stepIndex >= len(m.steps) {
			m.steps = nil
			m.menuPos = 0
			// Oracle already verified the target. Refresh only the services setup changed.
			if _, ok := m.cfg.provider.(oracleProvider); ok && m.state.VMExists {
				m.cloudLoaded, m.servicesLoaded, m.servicesRefreshing = true, false, true
				m.statusText = ""
				m.syncMenu()
				return m, servicesDetectCmd(m.cfg, m.state)
			}
			// Don't offer to resume setup using the pre-provisioning checks.
			m.cloudLoaded, m.servicesLoaded = false, false
			m.refreshing = true
			m.statusText = "Checking cloud"
			return m, fullDetectCmd(m.cfg, m.state.Account, m.state.Accounts)
		}
		m.steps[m.stepIndex].State = 1
		m.busy = true
		return m, m.runCurrentStep()
	case provisionAuthDoneMsg:
		m.statusText = ""
		if msg.err != nil {
			return m.Update(stepDoneMsg{index: m.stepIndex, cfg: m.cfg, err: msg.err, output: msg.err.Error()})
		}
		m.busy = true
		return m, m.runCurrentStep()
	case authDoneMsg:
		if m.providerChoice.usesOracle() {
			if m.oracleShare != nil && msg.err != nil {
				m.busy, m.statusText, m.oracle.problem = false, "", msg.err.Error()
				return m, nil
			}
			next := m.oraclePicker()
			if msg.err != nil {
				next.oracle.problem = "Oracle API key setup cancelled or failed."
			} else if next.oracle.problem == "" {
				if next.accountPos >= len(next.oracleAccounts) || next.oracleAccounts[next.accountPos].profile != m.oracleAccount.profile {
					next.oracle.problem = "The new OCI profile was not found."
				} else {
					added := next.oracleAccounts[next.accountPos]
					next.statusText = "Account added. Confirm the tenancy before connecting."
					for _, other := range next.oracleAccounts {
						if other.profile != added.profile && other.tenancy == added.tenancy {
							next.oracle.problem = "Same tenancy as " + other.label() + ". Both profiles manage the same VM."
							next.statusText = ""
							break
						}
					}
				}
			}
			return next, nil
		}
		m.busy = true
		if msg.err != nil {
			m.lastErr = msg.err
			m.lastOutput = msg.err.Error()
		}
		return m, m.checkSession()
	case portDoneMsg:
		m.busy = false
		if msg.err != nil {
			return m.showError(screenServer, msg.err, msg.err.Error())
		}
		m.statusText = fmt.Sprintf("%s port %d open", msg.protocol, msg.port)
		if msg.closing {
			m.statusText = fmt.Sprintf("%s port %d · public rule removed", msg.protocol, msg.port)
		}
		return m, nil
	case actionDoneMsg:
		m.busy = false
		m.cfg = msg.cfg
		if msg.err != nil {
			return m.showError(screenServer, msg.err, msg.output)
		}
		m.statusText = msg.name + " complete"
		m.refreshing = true
		return m, fullDetectCmd(m.cfg, m.state.Account, m.state.Accounts)
	case rebuildReadyMsg:
		m.cfg = msg.cfg
		m.billingID = msg.billingID
		m.confirm = confirmNone
		return m.startFrom(stepVM)
	case renameDoneMsg:
		m.busy = false
		if msg.err != nil {
			return m.showError(screenServer, msg.err, msg.output)
		}
		m.cfg = msg.cfg
		m.editingSite, m.siteInput, m.siteError = false, "", ""
		m.siteCursor = 0
		m.refreshing = true
		return m, fullDetectCmd(m.cfg, m.state.Account, m.state.Accounts)
	case browserDoneMsg:
		if msg.err != nil {
			return m.showError(m.screen, msg.err, msg.err.Error())
		}
		return m, nil
	case billingActionMsg:
		if msg.err != nil {
			return m.showError(screenBilling, msg.err, msg.err.Error())
		}
		m.statusText = msg.status
		if msg.refresh {
			m.refreshing = true
			return m, fullDetectCmd(m.cfg, m.state.Account, m.state.Accounts)
		}
		return m, nil
	}

	key, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return m, nil
	}
	k := key.String()
	if k == "ctrl+c" {
		return m, tea.Quit
	}
	switch k {
	case "pgup":
		_, m.page = m.viewport(-1)
		return m, nil
	case "pgdown":
		_, m.page = m.viewport(1)
		return m, nil
	}
	m.page = 0
	if m.screen == screenFriends {
		return m.updateFriends(key)
	}
	if m.regionPicker != nil {
		return m.updateOracleRegion(key)
	}
	if (m.oracleSetupRegion != "" || m.oracleShare != nil) && !m.busy {
		return m.updateOracleSetup(key)
	}
	if m.portPrompt != nil {
		return m.updatePortInput(key)
	}
	if m.editingDomain {
		return m.updateDomainInput(key)
	}
	if m.editingSite {
		return m.updateSiteInput(key)
	}
	if k == "a" && !m.busy && m.screen != screenAccount && ((m.state.Gcloud && len(m.state.Accounts) > 0) || (m.providerChoice == chooseOracle && m.screen == screenServer && !m.refreshing)) {
		if m.providerChoice == chooseOracle {
			return m.oraclePicker(), nil
		}
		m.autoRoute = false
		m.retryAt = time.Time{}
		m.confirm = confirmNone
		m.screen = screenAccount
		m.accountPos = activeAccountPos(m.state.Accounts, m.state.Account)
		return m, nil
	}

	if k == "esc" && !m.busy && (m.screen == screenNeedGcloud || m.screen == screenAccount) {
		next := initialModel(m.cfg)
		next.width, next.height, next.providerChoice = m.width, m.height, m.providerChoice
		return next, nil
	}
	switch m.screen {
	case screenProvider:
		return m.updateProvider(k)
	case screenLoading:
		if k == "q" {
			return m, tea.Quit
		}
	case screenNeedGcloud:
		switch k {
		case "enter", "o":
			return m, openBrowserCmd(gcloudURL)
		case "r":
			m.screen, m.busy = screenLoading, true
			return m, m.checkSession()
		case "q":
			return m, tea.Quit
		}
	case screenAccount:
		return m.updateAccount(k)
	case screenBilling:
		switch k {
		case "up", "k":
			m.billingSetupPos--
			if m.billingSetupPos < 0 {
				m.billingSetupPos = 2
			}
		case "down", "j", "tab":
			m.billingSetupPos = (m.billingSetupPos + 1) % 3
		case "enter":
			switch m.billingSetupPos {
			case 0:
				return m, copyBillingLinkCmd(m.state.Account)
			case 1:
				return m, billingQRCmd(m.state.Account)
			case 2:
				m.statusText = "Opening billing"
				return m, openBrowserCmd(billingSetupURL(m.state.Account))
			}
		case "o":
			m.statusText = "Opening billing"
			return m, openBrowserCmd(billingSetupURL(m.state.Account))
		case "r":
			if !m.refreshing {
				m.refreshing = true
				return m, fullDetectCmd(m.cfg, m.state.Account, m.state.Accounts)
			}
		case "q":
			return m, tea.Quit
		}
	case screenLocation:
		switch k {
		case "up", "k":
			m.locationPos--
			if m.locationPos < 0 {
				m.locationPos = len(freeLocations) - 1
			}
		case "down", "j", "tab":
			m.locationPos = (m.locationPos + 1) % len(freeLocations)
		case "enter":
			loc := freeLocations[m.locationPos]
			m.cfg.setRegion(m.state.Account, loc.Region)
			if err := saveConfig(m.cfg); err != nil {
				return m.showError(screenLocation, err, err.Error())
			}
			return m, m.route()
		case "q":
			return m, tea.Quit
		}
	case screenBillingPick:
		switch k {
		case "up", "k":
			if m.billingPos > 0 {
				m.billingPos--
			}
		case "down", "j":
			if m.billingPos < len(m.state.Billing)-1 {
				m.billingPos++
			}
		case "enter":
			if len(m.state.Billing) > 0 {
				m.billingID = m.state.Billing[m.billingPos].id()
				m.cfg.setBilling(m.state.Account, m.billingID)
				if err := saveConfig(m.cfg); err != nil {
					return m.showError(screenBillingPick, err, err.Error())
				}
				return m, m.route()
			}
		case "q":
			return m, tea.Quit
		}
	case screenServer:
		if m.refreshing && !m.cloudLoaded {
			if k == "q" {
				return m, tea.Quit
			}
			return m, nil
		}
		return m.updateServer(k)
	case screenConfirm:
		return m.updateConfirm(k)
	case screenDetails:
		switch k {
		case "enter", "esc", "q":
			m.screen = m.returnScreen
		}
	}
	return m, nil
}
