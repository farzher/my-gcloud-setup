package main

import (
	tea "charm.land/bubbletea/v2"
	"strings"
)

type providerChoice int

const (
	chooseGoogle providerChoice = iota
	chooseOracle
	chooseIncus
)

func (p providerChoice) usesOracle() bool {
	return p == chooseOracle || p == chooseIncus
}

func (m model) renderProvider() string {
	return m.header() + "\n\n" +
		m.providerRow("Google Cloud", "e2-micro", chooseGoogle) + "\n" +
		m.providerRow("Oracle Cloud", "Ampere A1", chooseOracle) + "\n" +
		m.providerRow("Friend servers", "Incus", chooseIncus) +
		"\n\n" + hintLine("↑↓", "move", "Enter", "select", "Q", "quit")
}

func (m model) providerRow(name, machine string, provider providerChoice) string {
	gap := m.contentWidth() - 4 - len(name) - len(machine)
	if gap > 1 {
		name += strings.Repeat(" ", gap) + machine
	}
	return m.choiceLine(name, m.providerChoice == provider)
}

func (m model) updateProvider(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "up", "k":
		m.providerChoice = (m.providerChoice + 2) % 3
	case "down", "j", "tab":
		m.providerChoice = (m.providerChoice + 1) % 3
	case "enter":
		if m.providerChoice.usesOracle() {
			return m.oraclePicker(), nil
		}
		m.cfg.provider = googleProvider{}
		m.syncMenu()
		m.screen, m.busy, m.statusText = screenLoading, true, "Checking account"
		return m, m.checkSession()
	case "q":
		return m, tea.Quit
	}
	return m, nil
}

func (m model) oraclePicker() model {
	next := initialModel(m.cfg)
	next.width, next.height, next.providerChoice = m.width, m.height, m.providerChoice
	next.screen = screenAccount
	next.oracle.cliMissing = !hasExecutable("oci")
	accounts, err := readOracleAccounts()
	if err != nil {
		next.oracle.problem = err.Error()
		return next
	}
	next.oracleAccounts = accounts
	for i, a := range accounts {
		if a.profile == m.oracleAccount.profile {
			next.accountPos = i
		}
	}
	return next
}

func (m model) renderOracleAccount() string {
	title := "Oracle Cloud · Choose account"
	if m.providerChoice == chooseIncus {
		title = "Friend servers · Choose Oracle host account"
	}
	body := m.header() + "\n\n" + titleStyle.Render(title) + "\n\n"
	if m.busy {
		return body + titleStyle.Render(m.statusText) + "\n\n" + m.sweep()
	}
	if m.regionPicker != nil {
		return m.renderOracleRegion()
	}
	if m.oracle.cliMissing {
		body += badStyle.Render("OCI CLI not found") + "\n\n" + button("Install OCI CLI")
		return body + "\n\n" + hintLine("Enter", "open", "R", "retry", "Esc", "providers", "Q", "quit")
	}
	if m.oracle.problem != "" {
		body += warnStyle.Render(m.oracle.problem) + "\n\n"
	}
	if m.statusText != "" {
		body += mutedStyle.Render(m.statusText) + "\n\n"
	}
	if m.oracleShare != nil {
		return body + m.renderOracleShare()
	}
	if m.oracleSetupRegion != "" {
		return body + "Home region  " + m.oracleSetupRegion + "\nAccount label  " + renderTextInput(m.oracleLabel, m.oracleCursor) +
			"\n\nUse a short label like work or personal.\nSign in to the intended account in your browser.\nOCI stores a long-lived API key on this PC.\n\n" + hintLine("Enter", "sign in", "Esc", "cancel")
	}
	for i, a := range m.oracleAccounts {
		label := a.label()
		if region := m.cfg.regionFor("oci:" + a.tenancy); region != "" {
			label += " · " + region
		}
		if domain := m.cfg.domainFor("oci:" + a.tenancy); domain != "" {
			label += " · " + domain
		}
		body += m.choiceLine(label, i == m.accountPos) + "\n"
	}
	body += m.choiceLine("+ Add my Oracle account", m.accountPos == len(m.oracleAccounts)) + "\n"
	body += m.choiceLine("+ Connect a friend's Oracle account", m.accountPos == len(m.oracleAccounts)+1)
	return body + "\n\n" + hintLine("↑↓", "move", "Enter", "select", "R", "reload", "Esc", "providers")
}

func (m model) updateOracleSetup(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.oracleShare != nil && m.oracleShare.public != "" {
		return m.updateOracleShare(key.String())
	}
	switch key.String() {
	case "esc":
		return m.oraclePicker(), nil
	case "enter":
		profile := oraclePrefix + "-" + strings.ToLower(m.oracleLabel)
		if !managedProfile.MatchString(profile) {
			m.oracle.problem = "Use 1–24 letters, digits, - or _; start with a letter or digit."
			return m, nil
		}
		accounts, err := readOracleAccounts()
		if err != nil {
			m.oracle.problem = err.Error()
			return m, nil
		}
		for _, a := range accounts {
			if a.profile == profile {
				m.oracle.problem = "That label is already in use."
				return m, nil
			}
		}
		m.oracleAccount = oracleAccount{profile: profile}
		if m.oracleShare != nil {
			share, err := newOracleShare(profile)
			if err != nil {
				m.oracle.problem = err.Error()
				return m, nil
			}
			m.oracleShare = &share
			return m.updateOracleShare("c")
		}
		m.busy, m.statusText = true, "Setting up Oracle API key"
		return m, oracleLoginCmd(m.oracleSetupRegion, profile)
	default:
		m.oracleLabel, m.oracleCursor, _ = editSingleLine(m.oracleLabel, m.oracleCursor, key, 24)
	}
	return m, nil
}

func (m model) updateOracleAccount(k string) (tea.Model, tea.Cmd) {
	count := len(m.oracleAccounts) + 2
	switch k {
	case "up", "k":
		m.accountPos = (m.accountPos + count - 1) % count
	case "down", "j", "tab":
		m.accountPos = (m.accountPos + 1) % count
	case "enter":
		if m.oracle.cliMissing {
			return m, openBrowserCmd(oracleCLIURL)
		}
		if m.accountPos > len(m.oracleAccounts) {
			m.oracle.problem, m.statusText = "", ""
			m.oracleShare = &oracleShare{}
			return m, nil
		}
		if m.accountPos == len(m.oracleAccounts) {
			m.oracle.problem, m.statusText = "", ""
			m.regionPicker = &oracleRegionPicker{}
			return m, nil
		}
		m.oracleAccount = m.oracleAccounts[m.accountPos]
		m.busy, m.statusText = true, "Checking "+m.oracleAccount.label()
		return m, m.checkSession()
	case "r":
		return m.oraclePicker(), nil
	case "q":
		return m, tea.Quit
	}
	return m, nil
}
