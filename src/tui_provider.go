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
		if m.providerChoice == chooseIncus {
			m.screen = screenFriends
			return m.friendAction("Refresh")
		}
		if m.providerChoice == chooseGoogle {
			m.cfg.provider = googleProvider{}
			m.syncMenu()
		}
		m.screen, m.busy, m.statusText = screenLoading, true, "Checking account"
		return m, m.checkSession()
	case "q":
		return m, tea.Quit
	}
	return m, nil
}

func (m model) renderOracleAccount() string {
	body := m.header() + "\n\n" + titleStyle.Render("Oracle Cloud · A1") + "\n\n"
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
	if m.oracle.homeRegion != "" {
		body += goodStyle.Render("API key connected") + "  " + m.oracle.homeRegion + " (home)\n\n"
	}
	if m.oracle.problem != "" {
		body += warnStyle.Render(m.oracle.problem) + "\n\n"
	}
	if m.cfg.OracleLoginRegion == "" {
		body += mutedStyle.Render("Choose your home region for one-time API key setup.") + "\n\n" + button("Choose home region")
	} else if m.oracle.homeRegion == "" {
		body += "Setup region  " + accentStyle.Render(m.cfg.OracleLoginRegion) + "   " + hintLine("C", "change") + "\n\n" + button("Set up API key in browser") + "\n" +
			mutedStyle.Render("Stores a long-lived key on this PC with your OCI user’s permissions.")
	}
	if m.oracle.homeRegion != "" {
		return body + "\n\n" + hintLine("R", "refresh", "Esc", "providers", "Q", "quit")
	}
	return body + "\n\n" + hintLine("Enter", "continue", "R", "retry", "Esc", "providers", "Q", "quit")
}

func (m model) updateOracleAccount(k string) (tea.Model, tea.Cmd) {
	switch k {
	case "enter", "c":
		if m.oracle.cliMissing {
			if k == "enter" {
				return m, openBrowserCmd(oracleCLIURL)
			}
			return m, nil
		}
		if m.oracle.homeRegion != "" {
			return m, nil
		}
		if k == "c" || m.cfg.OracleLoginRegion == "" {
			m.regionPicker = &oracleRegionPicker{pos: activeAccountPos(oracleRegions, m.cfg.OracleLoginRegion)}
			return m, nil
		}
		m.busy, m.statusText = true, "Setting up Oracle API key"
		return m, oracleLoginCmd(m.cfg.OracleLoginRegion)
	case "r":
		m.busy, m.statusText = true, "Checking account"
		return m, m.checkSession()
	case "q":
		return m, tea.Quit
	}
	return m, nil
}
