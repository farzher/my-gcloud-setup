package main

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"errors"
	"fmt"
	"github.com/charmbracelet/x/ansi"
	"strings"
	"time"
)

const enhancedWarning = "Enhanced may incur charges. Verify PAYG\npricing or trial credits in OCI. Downsize\nbefore trial expiry to avoid losing the VM."

func (m model) renderServer() string {
	var b strings.Builder
	b.WriteString(m.header() + "\n\n" + titleStyle.Render("Server"))
	name := m.cfg.nameFor(m.state.Account)
	if name != "" && !m.editingSite {
		b.WriteString("  " + mutedStyle.Render(name))
	}
	if p, ok := m.cfg.provider.(oracleProvider); ok {
		details := "A1 · " + p.region
		if p.size == a1Any {
			details = "A1 · Any (2/12 or 1/6) · " + p.region
		} else if p.size == a1AnyPAYG {
			details = "A1 · Any PAYG (4/24 → 2/12 → 1/6) · " + p.region
		} else if p.size == a1Small {
			details = "A1 · 1 OCPU · 6 GB · " + p.region
		} else if m.cloudLoaded {
			cpus, memory := p.resources()
			details = fmt.Sprintf("A1 · %d OCPUs · %d GB · %s", cpus, memory, p.region)
		}
		b.WriteString("\n" + mutedStyle.Render(details))
	} else if m.state.Account != "" {
		b.WriteString("\n" + mutedStyle.Render(m.state.Account))
	}
	b.WriteString("\n\n")

	if p := m.portPrompt; p != nil {
		title, action := "Open port to everyone (IPv4)", "open"
		if p.closing {
			title, action = "Remove public port rule (IPv4)", "close"
		}
		b.WriteString(titleStyle.Render(title) + "\n\n")
		for i, choice := range portChoices {
			if i == p.choice {
				b.WriteString(accentStyle.Render("[" + choice.label + "]"))
			} else {
				b.WriteString(mutedStyle.Render(" " + choice.label + " "))
			}
			b.WriteString("  ")
		}
		b.WriteString("\n\n")
		b.WriteString(accentStyle.Render("› ") + renderTextInput(p.value, p.cursor))
		if p.invalid {
			b.WriteString("\n\n" + badStyle.Render("Enter a port from 1 to 65535"))
		}
		b.WriteString("\n\n" + hintLine("Space", "open/close", "Tab", "protocol", "Enter", action, "Esc", "cancel"))
		return b.String()
	}

	if m.editingDomain {
		b.WriteString(titleStyle.Render("Domain") + "\n\n")
		b.WriteString(accentStyle.Render("› ") + renderTextInput(m.domainInput, m.domainCursor))
		if m.domainError != "" {
			b.WriteString("\n\n" + badStyle.Render(m.domainError))
		}
		b.WriteString("\n\n" + hintLine("Enter", "save", "Esc", "cancel"))
		return b.String()
	}

	if m.editingSite {
		b.WriteString(titleStyle.Render("Domain / name") + "\n\n")
		b.WriteString(accentStyle.Render("› ") + renderTextInput(m.siteInput, m.siteCursor))
		if m.siteError != "" {
			b.WriteString("\n\n" + badStyle.Render(m.siteError))
		}
		if m.cfg.Project == "" {
			b.WriteString("\n\n" + hintLine("Enter", "save", "Esc", "accounts"))
		} else {
			b.WriteString("\n\n" + hintLine("Enter", "save", "Esc", "cancel"))
		}
		return b.String()
	}

	if m.refreshing && !m.cloudLoaded {
		if m.providerChoice == chooseOracle {
			if domain := m.cfg.domainFor(m.state.Account); domain != "" {
				b.WriteString("Domain  " + domain + "\n\n")
			}
			b.WriteString(spinner(m.frame) + " " + mutedStyle.Render("Checking Oracle resources and quotas"))
			b.WriteString("\n\n" + hintLine("Q", "quit"))
		} else {
			b.WriteString(spinner(m.frame) + " " + mutedStyle.Render("Checking cloud"))
			b.WriteString("\n\n" + hintLine("A", "accounts", "Q", "quit"))
		}
		return b.String()
	}

	if (!m.state.VMExists && len(m.steps) == 0) || m.cfg.disabledFor(m.state.Account) {
		if m.vmScanAccount != m.state.Account {
			b.WriteString(spinner(m.frame) + " " + mutedStyle.Render("Checking existing VMs"))
			b.WriteString("\n\n" + hintLine("A", "accounts", "Q", "quit"))
			return b.String()
		}
		if m.otherVMCount > 0 && !m.vmWarningAck {
			label := fmt.Sprintf("⚠ %d other VM", m.otherVMCount)
			if m.otherVMCount != 1 {
				label += "s"
			}
			b.WriteString(warnStyle.Render(label))
			if len(m.otherVMs) > 0 {
				b.WriteString("\n" + mutedStyle.Render(m.otherVMs[0].Project+"/"+m.otherVMs[0].Name))
			}
			b.WriteString("\n\n" + hintLine("Enter", "acknowledge", "A", "accounts", "Q", "quit"))
			return b.String()
		}
		if p, ok := m.cfg.provider.(oracleProvider); ok && !m.state.VMExists {
			b.WriteString(m.choiceLine("Standard · 2 OCPUs / 12 GB", p.size == a1Standard) + "\n")
			b.WriteString(m.choiceLine("Any · Standard or Small (1 OCPU / 6 GB)", p.size == a1Any) + "\n")
			b.WriteString(m.choiceLine("Any (PAYG) · Enhanced → Standard → Small", p.size == a1AnyPAYG) + "\n")
			b.WriteString(m.choiceLine("Enhanced · 4 OCPUs / 24 GB", p.size == a1Enhanced) + "\n")
			fmt.Fprintf(&b, "\n%d GB disk · Ubuntu 24.04 ARM64\nPublic SSH, HTTP and HTTPS\n\n", oracleDisk)
			if c := m.capacity; c != nil && c.table != "" {
				b.WriteString(c.table + "\n")
				if c.nextCheck.IsZero() {
					b.WriteString(spinner(m.frame) + " Refreshing capacity\n")
				} else {
					if best, ok := c.bestAvailable(p.size); ok {
						names := [...]string{a1Standard: "Standard", a1Small: "Small", a1Enhanced: "Enhanced"}
						b.WriteString(accentStyle.Render(names[best]+" available!") + "\n")
					}
					seconds := max(0, int(time.Until(c.nextCheck).Seconds()))
					fmt.Fprintf(&b, "Auto-check in %d:%02d · %s\n", seconds/60, seconds%60, hintLine("R", "refresh"))
				}
			} else {
				b.WriteString(spinner(m.frame) + " Checking host capacity\n\n")
			}
			if p.size == a1AnyPAYG {
				b.WriteString(warnStyle.Render("Only confirm if this PAYG tenancy includes\n3,000 OCPU-hours and 18,000 GB-hours/month.\nShared usage may incur charges."))
				b.WriteString("\n\n" + hintLine("↑↓", "size", "Y", "confirm allowance & create", "Q", "quit"))
			} else if p.size == a1Enhanced {
				b.WriteString(warnStyle.Render(enhancedWarning))
				b.WriteString("\n\n" + hintLine("↑↓", "size", "Y", "accept risk & create", "Q", "quit"))
			} else {
				b.WriteString(hintLine("↑↓", "size", "Enter", "create", "Q", "quit"))
			}
			return b.String()
		}
		b.WriteString(button("Create"))
		b.WriteString("\n\n" + hintLine("Enter", "create", "A", "accounts", "Q", "quit"))
		return b.String()
	}

	if len(m.steps) > 0 {
		done := 0
		for _, step := range m.steps {
			if step.State == 2 {
				done++
			}
		}
		label := fmt.Sprintf("%d / %d", done, len(m.steps))
		size := max(1, m.contentWidth()-len(label)-2)
		filled := size * done / len(m.steps)
		b.WriteString(accentStyle.Render(strings.Repeat("━", filled)) + trackStyle.Render(strings.Repeat("━", size-filled)) + "  " + mutedStyle.Render(label) + "\n\n")
		for i, s := range m.steps {
			icon := mutedStyle.Render("·")
			switch s.State {
			case 1:
				icon = spinner(m.frame)
			case 2:
				icon = goodStyle.Render("✓")
			case 3:
				if i == m.stepIndex && !m.retryAt.IsZero() {
					icon = warnStyle.Render("…")
				} else {
					icon = badStyle.Render("✕")
				}
			}
			line := fmt.Sprintf("%s %-12s", icon, s.Name)
			if s.Detail != "" {
				line += " " + mutedStyle.Render(s.Detail)
			}
			b.WriteString(line + "\n")
		}
		if !m.retryAt.IsZero() {
			seconds := max(0, int(time.Until(m.retryAt).Seconds()))
			fmt.Fprintf(&b, "\nNo A1 server available for this size. Retrying in %d:%02d\n\n", seconds/60, seconds%60)
			b.WriteString(hintLine("R", "retry now", "Esc", "cancel", "Q", "quit"))
			return b.String()
		}
		if !m.busy && m.stepIndex < len(m.steps) && m.steps[m.stepIndex].State == 3 {
			b.WriteString("\n" + badStyle.Render(shortError(m.lastErr)))
			if errors.Is(m.lastErr, errDNSRequired) {
				b.WriteString("\n" + warnStyle.Render("A "+m.cfg.domainFor(m.state.Account)+" → "+m.state.StaticIP))
				b.WriteString("\n\n" + hintLine("R", "retry", "S", "HTTP for now"))
				b.WriteString("\n" + hintLine("D", "details", "A", "accounts", "Q", "quit"))
			} else if m.steps[m.stepIndex].Name == stepHTTPS {
				b.WriteString("\n\n" + hintLine("R", "retry", "S", "HTTP for now"))
				b.WriteString("\n" + hintLine("D", "details", "A", "accounts", "Q", "quit"))
			} else {
				b.WriteString("\n\n" + hintLine("R", "retry", "D", "details", "A", "accounts", "Q", "quit"))
			}
		}
		return b.String()
	}

	status := strings.ToUpper(m.state.Instance.Status)
	if status == "" {
		status = "—"
	}
	ip := m.state.Instance.ip()
	if ip == "" {
		ip = m.state.StaticIP
	}

	type statusRow struct {
		name, detail string
		ok, warn     bool
	}
	rows := []statusRow{
		{"VM", status, status == "RUNNING", status != "RUNNING"},
		{"IP", ip, ip != "", false},
	}
	if m.servicesLoaded {
		rows = append(rows,
			statusRow{"Pi", chatGPTModel + " · " + chatGPTEffort, m.state.PiReady, false},
			statusRow{"GitHub", m.cfg.repoFor(m.state.Account), m.state.GitHubReady, false},
		)
	} else {
		rows = append(rows,
			statusRow{"Pi", "checking…", false, false},
			statusRow{"GitHub", "checking…", false, false},
		)
	}

	domain := m.cfg.domainFor(m.state.Account)
	if domain != "" {
		if !m.servicesLoaded {
			rows = append(rows, statusRow{"HTTPS", "checking… · " + domain, false, false})
		} else {
			detail := domain
			warn := false
			if !m.state.HTTPSReady {
				warn = true
				if m.state.DNSReady {
					detail = "SSL pending · " + domain
				} else {
					detail = "pending DNS · " + domain
				}
			}
			rows = append(rows, statusRow{"HTTPS", detail, m.state.HTTPSReady, warn})
		}
	} else if m.servicesLoaded {
		rows = append(rows, statusRow{"Web", "HTTP · no domain", m.state.WebReady, false})
	} else {
		rows = append(rows, statusRow{"Web", "checking…", false, false})
	}
	if status == "RUNNING" {
		if m.servicesLoaded {
			backup, fresh := backupStatus(m.state.BackupTime)
			rows = append(rows, statusRow{"Backup", backup, fresh, !fresh})
		} else {
			rows = append(rows, statusRow{"Backup", "checking…", false, false})
		}
	}
	var info strings.Builder
	for _, r := range rows {
		icon := mutedStyle.Render("·")
		if r.warn {
			icon = warnStyle.Render("!")
		} else if r.ok {
			icon = goodStyle.Render("✓")
		}
		info.WriteString(fmt.Sprintf("%s %-7s", icon, r.name))
		if r.detail != "" {
			info.WriteString(" " + mutedStyle.Render(r.detail))
		}
		info.WriteString("\n")
	}
	if m.servicesLoaded && domain != "" && !m.state.HTTPSReady && !m.state.DNSReady && ip != "" {
		info.WriteString(mutedStyle.Render("  A "+domain+" → "+ip) + "\n")
	}

	width := m.contentWidth()
	menuWidth := width
	split := width >= 66
	if split {
		menuWidth = 25
	}
	var menu []string
	for i, item := range m.menu {
		menu = append(menu, selection(item, i == m.menuPos, menuWidth))
	}
	summary := strings.TrimSuffix(info.String(), "\n")
	if split {
		left := width - menuWidth - 3
		summary = ansi.Wrap(summary, left, "")
		divider := trackStyle.Render(strings.TrimSuffix(strings.Repeat(" │ \n", max(len(menu), lipgloss.Height(summary))), "\n"))
		b.WriteString(lipgloss.JoinHorizontal(lipgloss.Top, lipgloss.NewStyle().Width(left).Render(summary), divider, strings.Join(menu, "\n")) + "\n")
	} else {
		b.WriteString(summary + "\n\n" + strings.Join(menu, "\n") + "\n")
	}
	if step := m.pendingSetup(); step != "" {
		b.WriteString("\n" + warnStyle.Render("Setup updates available · "+string(step)) + "\n")
	}
	if m.servicesLoaded && len(m.state.CostWarnings) > 0 {
		b.WriteString("\n" + warnStyle.Render("⚠ Potential billing") + "\n")
		for _, warning := range m.state.CostWarnings {
			b.WriteString(mutedStyle.Render("  "+warning) + "\n")
		}
	}
	if m.busy && m.statusText != "" {
		b.WriteString("\n" + spinner(m.frame) + " " + m.statusText)
	} else if m.refreshing {
		b.WriteString("\n" + spinner(m.frame) + " " + mutedStyle.Render("Refreshing cloud · showing last known status"))
		b.WriteString("\n" + hintLine("↑↓", "move", "Q", "quit"))
		return b.String()
	} else if m.servicesRefreshing {
		b.WriteString("\n" + spinner(m.frame) + " " + mutedStyle.Render("Checking services"))
	} else if m.statusText != "" {
		b.WriteString("\n" + mutedStyle.Render(m.statusText))
	}
	hints := hintLine("↑↓", "move", "Enter", "open", "A", "accounts", "R", "refresh", "Q", "quit")
	if lipgloss.Width(hints) > width {
		hints = hintLine("↑↓", "move", "Enter", "open") + "\n" + hintLine("A", "accounts", "R", "refresh", "Q", "quit")
	}
	b.WriteString("\n" + hints)
	return b.String()
}

func renderTextInput(value string, cursor int) string {
	r := []rune(value)
	if cursor < 0 {
		cursor = 0
	}
	if cursor > len(r) {
		cursor = len(r)
	}
	return string(r[:cursor]) + accentStyle.Render("▌") + string(r[cursor:])
}

func backupStatus(value string) (string, bool) {
	if value == "" {
		return "never", false
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return "unknown", false
	}
	age := time.Since(t)
	if age < 0 {
		age = 0
	}
	fresh := age < 36*time.Hour
	switch {
	case age < time.Minute:
		return "just now", fresh
	case age < time.Hour:
		return fmt.Sprintf("%dm ago", age/time.Minute), fresh
	case age < 24*time.Hour:
		return fmt.Sprintf("%dh ago", age/time.Hour), fresh
	default:
		return fmt.Sprintf("%dd ago", age/(24*time.Hour)), fresh
	}
}

func (m model) renderConfirm() string {
	var title string
	var options []string
	switch m.confirm {
	case confirmResize:
		title = "Resize Oracle A1 in place?"
		options = []string{"Enhanced · 4 OCPUs / 24 GB", "Cancel"}
		if p, ok := m.cfg.provider.(oracleProvider); ok && p.size != a1Standard {
			options[0] = "Standard · 2 OCPUs / 12 GB"
		} else {
			title += "\n\n" + enhancedWarning
		}
		title += "\n\nKeeps the VM and disk. A running server\nwill reboot. Save your work first."
	case confirmRebuild:
		title = "Rebuild server?"
		options = []string{"Rebuild · keep IP/repo", "Cancel"}
		if m.providerChoice == chooseOracle {
			options[0] = "Back up and rebuild · new IP, update DNS"
		}
	case confirmDestroy:
		title = "Destroy server?"
		options = []string{"VM · keep IP/repo", "VM + IP · keep repo", "Cancel"}
		if m.providerChoice == chooseOracle {
			options = []string{"Delete VM, disk and IP · keep repo and network", "Cancel"}
		}
	}
	var b strings.Builder
	question, description, _ := strings.Cut(title, "\n\n")
	tone := warnStyle
	if m.confirm == confirmDestroy {
		tone = badStyle
	}
	b.WriteString(m.header() + "\n\n" + tone.Bold(true).Render(question) + "\n\n")
	if description != "" {
		b.WriteString(description + "\n\n")
	}
	for i, s := range options {
		b.WriteString(m.choiceLine(s, i == m.confirmPos) + "\n")
	}
	b.WriteString("\n" + hintLine("↑↓", "move", "Enter", "select", "Esc", "back"))
	return b.String()
}

func (m model) renderDetails() string {
	text := strings.TrimSpace(m.lastOutput)
	if text == "" && m.lastErr != nil {
		text = m.lastErr.Error()
	}
	if text == "" {
		text = "—"
	}
	lines := strings.Split(text, "\n")
	if len(lines) > 14 {
		lines = lines[len(lines)-14:]
	}
	for i := range lines {
		lines[i] = ansi.Truncate(lines[i], m.contentWidth(), "…")
	}
	var b strings.Builder
	b.WriteString(m.header() + "\n\n")
	if m.lastErr != nil {
		b.WriteString(badStyle.Render("Error"))
	} else {
		b.WriteString(titleStyle.Render("Details"))
	}
	if m.lastCommand != "" {
		b.WriteString("\n\n" + mutedStyle.Render("$ "+m.lastCommand))
	}
	b.WriteString("\n\n" + strings.Join(lines, "\n") + "\n\n" + hintLine("Enter/Esc", "back", "A", "accounts"))
	return b.String()
}

func (m model) showError(back screen, err error, output string) (tea.Model, tea.Cmd) {
	m.busy = false
	m.lastErr, m.lastOutput, m.returnScreen = err, output, back
	m.screen = screenDetails
	return m, nil
}

func (m *model) resetAccountTransient() {
	m.capacity, m.retryAt = nil, time.Time{}
	m.billingID, m.billingPos, m.accountPos = "", 0, 0
	m.otherVMs, m.otherVMCount, m.vmScanAccount = nil, 0, ""
	m.vmScanBusy, m.vmWarningAck = false, false
	m.editingSite, m.siteInput, m.siteError = false, "", ""
	m.siteCursor = 0
	m.editingDomain, m.domainInput, m.domainError = false, "", ""
	m.domainCursor = 0
	m.portPrompt = nil
	m.steps, m.stepIndex = nil, 0
	m.lastErr, m.lastOutput, m.lastCommand = nil, "", ""
	m.refreshing, m.servicesRefreshing = false, false
	m.cloudLoaded, m.servicesLoaded = false, false
}

func (m model) choiceLine(label string, active bool) string {
	return selection(label, active, m.contentWidth())
}

func selection(label string, active bool, width int) string {
	if active {
		return selectedStyle.Width(width).Render(" › " + label)
	}
	return "   " + label
}

func button(label string) string {
	return lipgloss.NewStyle().Padding(0, 2).Background(accent).Foreground(lipgloss.Color("#10262D")).Bold(true).Render(label)
}

// A short pulse travels back and forth while the duration is unknown.
func (m model) sweep() string {
	width := m.contentWidth()
	span := max(1, (width-1)/2)
	pos := m.frame % (2 * span)
	if pos > span {
		pos = 2*span - pos
	}
	center := pos * (width - 1) / span
	var b strings.Builder
	for i := 0; i < width; i++ {
		d := max(i-center, center-i)
		switch {
		case d < 2:
			b.WriteString(accentStyle.Render("━"))
		case d < 4:
			b.WriteString(mutedStyle.Render("─"))
		default:
			b.WriteString(trackStyle.Render("─"))
		}
	}
	return b.String()
}

func spinner(frame int) string {
	frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	return accentStyle.Render(frames[frame%len(frames)])
}

func activeAccountPos(accounts []string, active string) int {
	for i, a := range accounts {
		if a == active {
			return i
		}
	}
	return 0
}
