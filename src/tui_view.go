package main

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"strings"
)

func (m model) pendingSetup() stepName {
	if m.state.VMExists && m.servicesLoaded && strings.EqualFold(m.state.Instance.Status, "RUNNING") {
		plan := setupPlan(m.state, m.cfg)
		if i := plan.firstMissing(); i >= 0 {
			return plan[i].Name
		}
	}
	return ""
}

func (m *model) syncMenu() {
	power := "Stop"
	if strings.EqualFold(m.state.Instance.Status, "TERMINATED") || strings.EqualFold(m.state.Instance.Status, "STOPPED") {
		power = "Start"
	}
	domainAction := "Add domain"
	if m.cfg.domainFor(m.state.Account) != "" {
		domainAction = "Domain / HTTPS"
	}
	m.menu = []string{"Pi", "Picogram", "SSH", "Console", domainAction, "Restart", power}
	if p, ok := m.cfg.provider.(oracleProvider); ok {
		m.menu = append(m.menu, "Open / close port")
		if p.size == a1Small {
			m.menu = append(m.menu, "Upgrade to Standard")
		} else if p.size == a1Enhanced {
			m.menu = append(m.menu, "Downgrade to Standard")
		} else {
			m.menu = append(m.menu, "Upgrade to Enhanced")
		}
	}
	m.menu = append(m.menu, "Rebuild", "Destroy", "Accounts")
	// Append so a background service check never shifts the selected action.
	if m.pendingSetup() != "" {
		m.menu = append(m.menu, "Continue setup")
	}
	if m.menuPos >= len(m.menu) {
		m.menuPos = max(0, len(m.menu)-1)
	}
}

func (m model) activateMenu() (tea.Model, tea.Cmd) {
	if m.menuPos < 0 || m.menuPos >= len(m.menu) {
		return m, nil
	}
	switch m.menu[m.menuPos] {
	case "Pi":
		m.external = externalPi
		return m, tea.Quit
	case "Picogram":
		m.external = externalPicogram
		return m, tea.Quit
	case "SSH":
		m.external = externalSSH
		return m, tea.Quit
	case "Console":
		if p, ok := m.cfg.provider.(oracleProvider); ok {
			return m, openBrowserCmd("https://cloud.oracle.com/compute/instances/" + p.instanceID + "?region=" + p.region)
		}
		return m, openBrowserCmd(cloudConsoleURL(m.cfg.Project))
	case "Add domain", "Domain / HTTPS":
		m.editingDomain = true
		m.domainInput = m.cfg.domainFor(m.state.Account)
		m.domainCursor = len([]rune(m.domainInput))
		m.domainError = ""
	case "Continue setup":
		if step := m.pendingSetup(); step != "" {
			return m.startFrom(step)
		}
	case "Open / close port":
		m.portPrompt = &portPrompt{}
	case "Restart":
		m.busy, m.statusText = true, "Restarting"
		return m, lifecycleCmd("Restart", m.cfg, "reset")
	case "Stop":
		m.busy, m.statusText = true, "Stopping"
		return m, lifecycleCmd("Stop", m.cfg, "stop")
	case "Start":
		m.busy, m.statusText = true, "Starting"
		return m, lifecycleCmd("Start", m.cfg, "start")
	case "Upgrade to Standard", "Upgrade to Enhanced", "Downgrade to Standard":
		m.screen, m.confirm, m.confirmPos = screenConfirm, confirmResize, 1
	case "Rebuild":
		m.screen, m.confirm, m.confirmPos = screenConfirm, confirmRebuild, 1
	case "Destroy":
		m.screen, m.confirm, m.confirmPos = screenConfirm, confirmDestroy, 2
		if m.providerChoice == chooseOracle {
			m.confirmPos = 1
		}
	case "Accounts":
		if m.providerChoice == chooseOracle {
			return m.oraclePicker(), nil
		}
		m.autoRoute = false
		m.screen = screenAccount
		m.accountPos = activeAccountPos(m.state.Accounts, m.state.Account)
	}
	return m, nil
}

func (m model) runConfirmed() (tea.Model, tea.Cmd) {
	switch m.confirm {
	case confirmResize:
		if p, ok := m.cfg.provider.(oracleProvider); ok && m.confirmPos == 0 {
			m.screen, m.confirm, m.busy = screenServer, confirmNone, true
			m.statusText = "Resizing Oracle server"
			return m, func() tea.Msg {
				err := p.resize(m.cfg)
				return actionDoneMsg{name: "Resize", cfg: m.cfg, err: err}
			}
		}
	case confirmRebuild:
		if m.confirmPos == 0 {
			m.screen, m.busy = screenServer, true
			m.statusText = "Rebuilding"
			return m, rebuildCmd(m.cfg, m.billingID)
		}
	case confirmDestroy:
		m.statusText = "Destroying server"
		switch m.confirmPos {
		case 0:
			m.screen, m.busy = screenServer, true
			return m, destroyCmd(m.cfg, false)
		case 1:
			if m.providerChoice == chooseGoogle {
				m.screen, m.busy = screenServer, true
				return m, destroyCmd(m.cfg, true)
			}
		}
	}
	m.screen, m.confirm, m.statusText = screenServer, confirmNone, ""
	return m, nil
}

func (m model) View() tea.View {
	w, h := m.width, m.height
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 24
	}
	m.width, m.height = w, h
	width := m.contentWidth()
	body, _ := m.viewport(0)
	// Give the content priority over decorative space on short terminals.
	frame := lipgloss.NewStyle()
	if w >= 40 && lipgloss.Height(body)+2 <= h {
		frame = frame.Border(lipgloss.RoundedBorder()).BorderForeground(edge).Padding(0, 2)
		if lipgloss.Height(body)+4 <= h {
			frame = frame.Padding(1, 2)
		}
	}
	card := frame.Width(width + frame.GetHorizontalFrameSize()).Render(body)
	v := tea.NewView(lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, card))
	v.AltScreen = true
	return v
}

// Keep the selection in view by default. On very short screens allow
// paging to reach off-screen warnings, instructions and diagnostic output.
func (m model) viewport(delta int) (string, int) {
	h := max(1, m.height)
	body := ansi.Wrap(m.render(), m.contentWidth(), "")
	if lipgloss.Height(body) <= h {
		return body, 0
	}
	body = strings.ReplaceAll(body, "\n\n", "\n")
	lines := strings.Split(body, "\n")
	if len(lines) <= h {
		return body, 0
	}
	rows := max(1, h-1)
	end := len(lines) - rows
	start := 0
	if m.screen == screenDetails || (m.screen == screenServer && len(m.steps) > 0 && !m.busy) {
		start = end
	} else {
		for i, line := range lines {
			plain := ansi.Strip(line)
			if strings.Contains(plain, "› ") || strings.Contains(plain, "▌") {
				start = min(end, max(0, i-rows/2))
				break
			}
		}
	}
	if m.page > 0 {
		start = m.page - 1
	}
	start = max(0, min(end, start+delta*rows))
	visible := strings.Join(lines[start:start+rows], "\n")
	if h == 1 {
		return visible, start + 1
	}
	hint := "PgUp / PgDn"
	if start == 0 {
		hint = "PgDn ↓"
	} else if start == end {
		hint = "PgUp ↑"
	}
	return visible + "\n" + mutedStyle.Render(ansi.Truncate(hint, m.contentWidth(), "")), start + 1
}

func (m model) render() string {
	switch m.screen {
	case screenProvider:
		return m.renderProvider()
	case screenFriends:
		return m.renderFriends()
	case screenLoading:
		label := m.statusText
		if label == "" {
			label = "Starting"
		}
		return m.header() + "\n\n" + titleStyle.Render(label) + "\n\n" + m.sweep()
	case screenNeedGcloud:
		return m.header() + "\n\n" + badStyle.Render("gcloud not found") + "\n\n" + button("Install gcloud") + "\n\n" + hintLine("Enter", "open", "R", "retry", "Esc", "providers", "Q", "quit")
	case screenAccount:
		if m.providerChoice.usesOracle() {
			return m.renderOracleAccount()
		}
		return m.renderAccount()
	case screenBilling:
		return m.renderBillingSetup()
	case screenBillingPick:
		return m.renderBilling()
	case screenLocation:
		return m.renderLocation()
	case screenServer:
		return m.renderServer()
	case screenConfirm:
		return m.renderConfirm()
	case screenDetails:
		return m.renderDetails()
	default:
		return m.header()
	}
}

func (m model) contentWidth() int {
	w := m.width
	if w <= 0 {
		w = 80
	}
	if w < 40 {
		return w
	}
	limit := 50
	if m.screen == screenServer || m.screen == screenDetails {
		limit = 80
	}
	return min(limit, w-8)
}

func (m model) header() string {
	brand := accentStyle.Render("◈") + " " + titleStyle.Render(appName)
	section := ""
	switch m.screen {
	case screenProvider:
		section = "Choose a provider"
	case screenFriends:
		section = "Friend servers · Incus"
	case screenAccount:
		section = "Accounts"
	case screenBilling, screenBillingPick:
		section = "Billing"
	case screenLocation:
		section = "Location"
	case screenServer, screenConfirm, screenLoading, screenNeedGcloud:
		section = "Google Cloud"
		if m.providerChoice.usesOracle() {
			section = "Oracle Cloud"
			if m.oracleAccount.profile != "" {
				section += " · " + m.oracleAccount.label()
			}
		}
	}
	if section == "" {
		return brand
	}
	gap := max(1, m.contentWidth()-lipgloss.Width(brand)-lipgloss.Width(section))
	return brand + strings.Repeat(" ", gap) + mutedStyle.Render(section)
}

func (m model) renderAccount() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n" + titleStyle.Render("Google Cloud") + "\n\n")
	for i, a := range m.state.Accounts {
		label := a
		if a == m.state.Account {
			label += "  ✓"
		}
		b.WriteString(m.choiceLine(label, i == m.accountPos) + "\n")
	}
	base := len(m.state.Accounts)
	b.WriteString(m.choiceLine("Add via browser", m.accountPos == base) + "\n")
	b.WriteString(m.choiceLine("Add via QR code", m.accountPos == base+1) + "\n")
	if m.refreshing {
		b.WriteString("\n" + spinner(m.frame) + " " + mutedStyle.Render("Refreshing current account"))
	} else if m.statusText != "" {
		b.WriteString("\n" + mutedStyle.Render(m.statusText))
	}
	b.WriteString("\n\n" + hintLine("↑↓", "move", "Enter", "select", "Esc", "providers", "Q", "quit"))
	return b.String()
}

func (m model) renderBillingSetup() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	b.WriteString(accentStyle.Render(m.state.Account) + "\n\n")
	b.WriteString("No billing account found.\n")
	b.WriteString(mutedStyle.Render("Create one for this Google account.") + "\n")
	b.WriteString(mutedStyle.Render("This screen checks automatically.") + "\n\n")
	for i, label := range []string{"Copy setup link", "QR code", "Open browser"} {
		b.WriteString(m.choiceLine(label, i == m.billingSetupPos) + "\n")
	}
	if m.statusText != "" && !m.refreshing {
		b.WriteString("\n" + goodStyle.Render(m.statusText))
	} else if m.refreshing {
		b.WriteString("\n" + spinner(m.frame) + " " + mutedStyle.Render("Checking billing"))
	} else {
		b.WriteString("\n" + mutedStyle.Render("Waiting for billing…"))
	}
	b.WriteString("\n\n" + hintLine("↑↓", "move", "Enter", "select"))
	b.WriteString("\n" + hintLine("A", "accounts", "R", "refresh", "Q", "quit"))
	return b.String()
}

func (m model) renderLocation() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	b.WriteString(accentStyle.Render(m.state.Account) + "\n\n")
	b.WriteString(mutedStyle.Render("Choose a Free Tier e2-micro region.") + "\n\n")
	for i, loc := range freeLocations {
		b.WriteString(m.choiceLine(loc.Label+" · "+loc.Place, i == m.locationPos) + "\n")
	}
	b.WriteString("\n\n" + hintLine("↑↓", "move", "Enter", "select"))
	b.WriteString("\n" + hintLine("A", "accounts", "Q", "quit"))
	return b.String()
}

func (m model) renderBilling() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n" + titleStyle.Render("Select a billing account") + "\n\n")
	for i, a := range m.state.Billing {
		name := a.DisplayName
		if name == "" {
			name = a.id()
		}
		b.WriteString(m.choiceLine(name, i == m.billingPos) + "\n")
	}
	b.WriteString("\n" + hintLine("↑↓", "move", "Enter", "select"))
	b.WriteString("\n" + hintLine("A", "accounts", "Q", "quit"))
	return b.String()
}

func hintLine(items ...string) string {
	var parts []string
	for i := 0; i+1 < len(items); i += 2 {
		parts = append(parts, titleStyle.Render(items[i])+" "+mutedStyle.Render(items[i+1]))
	}
	return strings.Join(parts, "  ")
}
