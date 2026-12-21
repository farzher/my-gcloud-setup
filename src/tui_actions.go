package main

import (
	tea "charm.land/bubbletea/v2"
	"strconv"
	"strings"
	"time"
	"unicode"
)

func editSingleLine(value string, cursor int, key tea.KeyPressMsg, maxLen int) (string, int, bool) {
	r := []rune(value)
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(r) {
		cursor = len(r)
	}

	switch key.String() {
	case "left":
		if cursor > 0 {
			cursor--
		}
		return value, cursor, false
	case "right":
		if cursor < len(r) {
			cursor++
		}
		return value, cursor, false
	case "home":
		return value, 0, false
	case "end":
		return value, len(r), false
	case "backspace":
		if cursor == 0 {
			return value, cursor, false
		}
		r = append(r[:cursor-1], r[cursor:]...)
		return string(r), cursor - 1, true
	case "delete":
		if cursor >= len(r) {
			return value, cursor, false
		}
		r = append(r[:cursor], r[cursor+1:]...)
		return string(r), cursor, true
	}

	text := key.Key().Text
	if text == "" {
		return value, cursor, false
	}
	for _, c := range text {
		if unicode.IsControl(c) {
			return value, cursor, false
		}
	}
	insert := []rune(text)
	if len(r)+len(insert) > maxLen {
		return value, cursor, false
	}
	r = append(r, make([]rune, len(insert))...)
	copy(r[cursor+len(insert):], r[cursor:len(r)-len(insert)])
	copy(r[cursor:], insert)
	return string(r), cursor + len(insert), true
}

func insertSingleLine(value string, cursor int, text string, maxLen int) (string, int, bool) {
	for _, c := range text {
		if unicode.IsControl(c) {
			return value, cursor, false
		}
	}
	r := []rune(value)
	insert := []rune(text)
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(r) {
		cursor = len(r)
	}
	if len(r)+len(insert) > maxLen {
		return value, cursor, false
	}
	r = append(r, make([]rune, len(insert))...)
	copy(r[cursor+len(insert):], r[cursor:len(r)-len(insert)])
	copy(r[cursor:], insert)
	return string(r), cursor + len(insert), len(insert) > 0
}

func (m model) updateSiteInput(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "enter":
		name, domain, err := parseSite(m.siteInput)
		if err != nil {
			m.siteError = err.Error()
			return m, nil
		}
		m.siteError = ""
		if m.cfg.Project == "" {
			m.cfg.setSite(m.state.Account, name, domain)
			m.cfg.setHTTPSDeferred(m.state.Account, false)
			if err = saveConfig(m.cfg); err != nil {
				return m.showError(screenServer, err, err.Error())
			}
			m.editingSite = false
			m.siteCursor = 0
			return m, m.route()
		}
		m.busy = true
		return m, renameSiteCmd(m.cfg, name, domain)
	case "esc":
		m.editingSite, m.siteInput, m.siteError = false, "", ""
		m.siteCursor = 0
		if m.cfg.Project == "" {
			if m.providerChoice == chooseOracle {
				return m.oraclePicker(), nil
			}
			m.autoRoute = false
			m.screen = screenAccount
			m.accountPos = activeAccountPos(m.state.Accounts, m.state.Account)
		}
		return m, nil
	}

	var changed bool
	m.siteInput, m.siteCursor, changed = editSingleLine(m.siteInput, m.siteCursor, key, 80)
	if changed {
		m.siteError = ""
	}
	return m, nil
}

type portDoneMsg struct {
	closing  bool
	protocol string
	port     int
	err      error
}

type portPrompt struct {
	closing bool
	choice  int
	value   string
	cursor  int
	invalid bool
}

func (m model) updatePortInput(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	p := m.portPrompt
	switch key.String() {
	case "space", " ":
		p.closing = !p.closing
	case "tab", "down":
		p.choice = (p.choice + 1) % len(portChoices)
	case "shift+tab", "up":
		p.choice = (p.choice + len(portChoices) - 1) % len(portChoices)
	case "esc":
		m.portPrompt = nil
	case "enter":
		n, err := strconv.ParseUint(p.value, 10, 16)
		if err != nil || n == 0 {
			p.invalid = true
			return m, nil
		}
		m.portPrompt = nil
		provider, ok := m.cfg.provider.(oracleProvider)
		if !ok {
			return m, nil
		}
		choice := portChoices[p.choice]
		action := "Opening "
		if p.closing {
			action = "Closing "
		}
		m.busy, m.statusText = true, action+choice.label+" port "+p.value
		return m, func() tea.Msg {
			err := provider.setPort(m.cfg, int(n), choice.protocols, p.closing)
			return portDoneMsg{closing: p.closing, protocol: choice.label, port: int(n), err: err}
		}
	default:
		p.value, p.cursor, _ = editSingleLine(p.value, p.cursor, key, 32)
		p.invalid = false
	}
	return m, nil
}

func (m model) updateDomainInput(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch key.String() {
	case "enter":
		_, domain, err := parseSite(m.domainInput)
		if err != nil || domain == "" {
			m.domainError = "enter a domain like example.com"
			return m, nil
		}
		m.cfg.setDomain(m.state.Account, domain)
		m.cfg.setHTTPSDeferred(m.state.Account, false)
		if err = saveConfig(m.cfg); err != nil {
			return m.showError(screenServer, err, err.Error())
		}
		m.editingDomain, m.domainInput, m.domainError = false, "", ""
		m.domainCursor = 0
		return m.startFrom(stepWeb)
	case "esc":
		m.editingDomain, m.domainInput, m.domainError = false, "", ""
		m.domainCursor = 0
		return m, nil
	}

	var changed bool
	m.domainInput, m.domainCursor, changed = editSingleLine(m.domainInput, m.domainCursor, key, 253)
	if changed {
		m.domainError = ""
	}
	return m, nil
}

func (m model) updateAccount(k string) (tea.Model, tea.Cmd) {
	if m.busy {
		if k == "q" {
			return m, tea.Quit
		}
		return m, nil
	}
	if m.providerChoice.usesOracle() {
		return m.updateOracleAccount(k)
	}
	count := len(m.state.Accounts) + 2
	if count < 2 {
		count = 2
	}
	switch k {
	case "up", "k":
		if m.accountPos > 0 {
			m.accountPos--
		}
	case "down", "j", "tab":
		m.accountPos++
		if m.accountPos >= count {
			m.accountPos = 0
		}
	case "q":
		return m, tea.Quit
	case "enter":
		if m.accountPos < len(m.state.Accounts) {
			target := m.state.Accounts[m.accountPos]
			m.autoRoute = true
			if target == m.state.Account {
				if m.cloudLoaded {
					m.screen = screenServer
					m.autoRoute = false
					return m, m.route()
				}
				m.screen = screenServer
				m.refreshing = true
				m.statusText = "Checking cloud"
				return m, fullDetectCmd(m.cfg, m.state.Account, m.state.Accounts)
			}
			m.busy = true
			m.cloudLoaded = false
			m.servicesLoaded = false
			m.servicesRefreshing = false
			m.screen = screenLoading
			m.statusText = "Switching account"
			return m, switchGoogleAccountCmd(target)
		}
		if m.accountPos == len(m.state.Accounts) {
			m.busy = true
			m.statusText = "Signing in"
			return m, googleBrowserAuthCmd()
		}
		m.busy = true
		m.statusText = "Signing in"
		return m, googleQRAuthCmd()
	}
	return m, nil
}

func (m *model) moveMenu(k string) {
	if k == "up" || k == "k" {
		m.menuPos = max(0, m.menuPos-1)
	} else if m.menuPos+1 < len(m.menu) {
		m.menuPos++
	}
}

func (m model) updateServer(k string) (tea.Model, tea.Cmd) {
	// Do not launch an action against the previous target while its identity
	// or status is being refreshed (notably just after a rebuild).
	if m.busy {
		return m, nil
	}
	if m.refreshing {
		switch k {
		case "q":
			return m, tea.Quit
		case "up", "k", "down", "j":
			if m.cloudLoaded && m.state.VMExists {
				m.moveMenu(k)
			}
		}
		return m, nil
	}
	if !m.retryAt.IsZero() {
		switch k {
		case "esc":
			m.retryAt = time.Time{}
			m.steps = nil
			m.lastErr = nil
			m.refreshing = true
			return m, fullDetectCmd(m.cfg, m.state.Account, nil)
		case "r", "enter":
			m.retryAt = time.Time{}
		case "q":
			return m, tea.Quit
		default:
			return m, nil
		}
	}
	if (!m.state.VMExists && len(m.steps) == 0) || m.cfg.disabledFor(m.state.Account) {
		if p, ok := m.cfg.provider.(oracleProvider); ok && !m.state.VMExists {
			switch k {
			case "r":
				if m.capacity == nil || !m.capacity.nextCheck.IsZero() {
					cmd := m.checkCapacity(p.oracleClient)
					return m, cmd
				}
				return m, nil
			case "up", "down":
				if k == "down" {
					p.size = min(a1Enhanced, p.size+1)
				} else {
					p.size = max(a1Standard, p.size-1)
				}
				m.cfg.provider = p
				return m, nil
			case "enter":
				if p.size.requiresConfirmation() {
					return m, nil
				}
			case "y":
				if p.size.requiresConfirmation() {
					k = "enter"
				}
			}
		}
		switch k {
		case "enter":
			if m.vmScanAccount != m.state.Account {
				return m, nil
			}
			if m.otherVMCount > 0 && !m.vmWarningAck {
				m.vmWarningAck = true
				return m, nil
			}
			m.cfg.setDisabled(m.state.Account, false)
			if err := saveConfig(m.cfg); err != nil {
				return m.showError(screenServer, err, err.Error())
			}
			m.startProvisionAt(0)
			return m, m.runCurrentStep()
		case "q":
			return m, tea.Quit
		}
		return m, nil
	}
	if len(m.steps) > 0 && m.stepIndex < len(m.steps) && m.steps[m.stepIndex].State == 3 {
		switch k {
		case "r", "enter":
			m.steps[m.stepIndex].State = 1
			m.busy = true
			return m, m.runCurrentStep()
		case "s":
			if name := m.steps[m.stepIndex].Name; name == stepDNS || name == stepHTTPS {
				m.cfg.setHTTPSDeferred(m.state.Account, true)
				if err := saveConfig(m.cfg); err != nil {
					return m.showError(screenServer, err, err.Error())
				}
				return m.skipHTTPS("HTTP for now")
			}
		case "d":
			m.returnScreen = screenServer
			m.screen = screenDetails
		case "q":
			return m, tea.Quit
		}
		return m, nil
	}

	switch k {
	case "up", "k", "down", "j":
		m.moveMenu(k)
	case "r":
		if !m.refreshing {
			m.refreshing = true
			m.statusText = "Refreshing"
			return m, fullDetectCmd(m.cfg, m.state.Account, m.state.Accounts)
		}
	case "q":
		return m, tea.Quit
	case "enter":
		return m.activateMenu()
	}
	return m, nil
}

func (m model) updateConfirm(k string) (tea.Model, tea.Cmd) {
	max := 1
	if m.confirm == confirmDestroy && m.providerChoice == chooseGoogle {
		max = 2
	}
	switch k {
	case "up", "k":
		if m.confirmPos > 0 {
			m.confirmPos--
		}
	case "down", "j":
		if m.confirmPos < max {
			m.confirmPos++
		}
	case "esc", "q":
		m.screen, m.confirm = screenServer, confirmNone
	case "enter":
		return m.runConfirmed()
	}
	return m, nil
}

func (m *model) route() tea.Cmd {
	if m.providerChoice == chooseGoogle {
		if !m.state.Gcloud {
			m.screen = screenNeedGcloud
			return nil
		}
		if m.state.Account == "" {
			m.screen = screenAccount
			m.accountPos = 0
			return nil
		}
		if len(m.state.Billing) == 0 {
			m.screen = screenBilling
			return nil
		}
		if len(m.state.Billing) == 1 {
			m.billingID = m.state.Billing[0].id()
			if m.cfg.billingFor(m.state.Account) != m.billingID {
				m.cfg.setBilling(m.state.Account, m.billingID)
				if err := saveConfig(m.cfg); err != nil {
					m.lastErr, m.lastOutput, m.returnScreen = err, err.Error(), screenServer
					m.screen = screenDetails
					return nil
				}
			}
		} else if m.billingID == "" {
			m.screen = screenBillingPick
			return nil
		}
	}
	m.screen = screenServer
	if strings.TrimSpace(m.cfg.nameFor(m.state.Account)) == "" {
		m.editingSite = true
		m.siteInput, m.siteError = "", ""
		m.siteCursor = 0
		return nil
	}
	if m.providerChoice == chooseGoogle && m.cfg.regionFor(m.state.Account) == "" {
		m.screen = screenLocation
		m.locationPos = 0
		return nil
	}
	m.steps = nil
	return nil
}

func (m model) startFrom(name stepName) (tea.Model, tea.Cmd) {
	m.startProvisionAt(setupPlan(m.state, m.cfg).index(name))
	return m, m.runCurrentStep()
}

func (m model) skipHTTPS(reason string) (tea.Model, tea.Cmd) {
	m.lastErr = nil
	dns := &m.steps[m.steps.index(stepDNS)]
	https := &m.steps[m.steps.index(stepHTTPS)]
	dns.State, dns.Detail = 2, reason
	https.State, https.Detail = 2, "deferred"
	m.stepIndex = m.steps.index(stepVerify)
	m.steps[m.stepIndex].State = 1
	m.busy = true
	return m, m.runCurrentStep()
}

func (m *model) startProvisionAt(index int) {
	m.capacity = nil
	m.screen = screenServer
	m.busy = true
	m.autoRoute = false
	m.lastErr, m.lastOutput, m.lastCommand = nil, "", ""
	m.steps = setupPlan(m.state, m.cfg)
	if index < 0 {
		index = 0
	}
	if index >= len(m.steps) {
		index = len(m.steps) - 1
	}
	for i := 0; i < index; i++ {
		m.steps[i].State = 2
	}
	m.stepIndex = index
	m.steps[index].State = 1
}
