package main

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

func (m model) openFriends(p oracleProvider) (tea.Model, tea.Cmd) {
	host, err := incusHost(p, m.cfg, m.state)
	if err != nil {
		m = m.oraclePicker()
		m.oracle.problem = err.Error()
		return m, nil
	}
	m.friends = friendMenu{host: host}
	m.screen = screenFriends
	return m.friendAction("Refresh")
}

type friendMenu struct {
	host                            incusProvider
	list                            []incusProvider
	selected                        incusProvider
	pos, cursor                     int
	editing                         bool
	input, confirm, notice, problem string
}

type friendResult struct {
	action string
	cfg    config
	list   []incusProvider
	err    error
}

func (f friendMenu) items() []string {
	if g := f.selected; g.ID != "" {
		if g.Status != "Running" {
			return []string{"Start", "Resume setup", "Delete"}
		}
		return []string{"Picogram", "Pi", "Shell", "Backup", "Publish HTTPS", "Restart", "Stop", "Resume setup", "Rebuild", "Delete"}
	}
	// The host returns null before preparation and [] for an empty pool.
	if f.list == nil {
		return []string{"Prepare host"}
	}
	var rows []string
	for _, g := range f.list {
		rows = append(rows, g.Name+" · "+g.Status)
	}
	return append(rows, "+ Create server")
}

func (m model) renderFriends() string {
	f := m.friends
	body := m.header() + "\n\nHost: " + m.oracleAccount.label() + " · " + m.state.StaticIP + "\n"
	if g := f.selected; g.ID != "" {
		body += titleStyle.Render(g.Domain) + " · " + g.Status + "\n" + fmt.Sprintf("%d CPU · %d GiB RAM · %d GiB disk\n", g.CPU, g.RAM, g.Disk)
		if g.Status != "New" && m.cfg.Repo != "" {
			body += m.cfg.Repo + "\n"
		} else if g.Status == "Running" && !m.busy && f.confirm == "" {
			body += warnStyle.Render("No linked repo. If setup stopped, choose Resume setup.") + "\n"
		}
	} else {
		if domain := m.cfg.domainFor(m.state.Account); domain != "" {
			body += domain + "\n"
		}
		if !m.busy && f.list == nil {
			body += "\nHost preparation required.\n"
		}
	}
	if m.busy {
		return body + "\n" + m.statusText + "\n" + m.sweep()
	}
	if f.problem != "" {
		body += "\n" + badStyle.Render(f.problem) + "\n"
	}
	if f.notice != "" {
		body += "\n" + goodStyle.Render(f.notice) + "\n"
	}
	if f.editing {
		return body + "\nDomain [CPU RAM-GiB Disk-GiB]\n" + mutedStyle.Render("josh.example.com 1 2 10") + "\n\n" + renderTextInput(f.input, f.cursor) + "\n\n" + hintLine("Enter", "review", "Esc", "cancel")
	}
	if f.confirm != "" {
		warning := map[string]string{
			"Prepare host": "Enable host-wide IPv4/IPv6 bridge filtering\nnow and at boot. On first setup, also install\nIncus, network tools, a 40 GiB pool, bridge\nand firewall rules.",
			"Create":       "Create a guest, private repo and HTTPS site.",
			"Rebuild":      "Backup, delete and reinstall this guest.\nBot credentials and non-backed-up files are lost.",
			"Delete":       "Permanently delete this guest and HTTPS site.\nNo final backup. GitHub repo is retained.",
			"Resume setup": "Reapply managed files and guest setup.",
		}[f.confirm]
		return body + "\n" + warnStyle.Render(warning) + "\n\n" + hintLine("Y", f.confirm, "Esc", "cancel")
	}
	for i, item := range f.items() {
		body += "\n" + m.choiceLine(item, i == f.pos)
	}
	return body + "\n\n" + hintLine("Enter", "select", "R", "refresh", "A", "accounts", "Esc", "back")
}

func parseFriend(input string) (incusProvider, error) {
	parts := strings.Fields(strings.ToLower(input))
	if len(parts) != 1 && len(parts) != 4 {
		return incusProvider{}, errors.New("Enter a domain, optionally followed by CPU RAM disk")
	}
	g := incusProvider{Name: strings.Split(parts[0], ".")[0], Domain: parts[0], ID: randomHex(16), CPU: 1, RAM: 2, Disk: 10, Status: "New"}
	if !validDomain(g.Domain) || !friendName.MatchString(g.Name) {
		return g, errors.New("Use a domain with a 2–31 character server name starting with a letter")
	}
	if len(parts) == 4 {
		g.CPU, _ = strconv.Atoi(parts[1])
		g.RAM, _ = strconv.Atoi(parts[2])
		g.Disk, _ = strconv.Atoi(parts[3])
		if g.CPU < 1 || g.CPU > 3 || g.RAM < 2 || g.RAM > 12 || g.Disk < 6 || g.Disk > 30 {
			return g, errors.New("CPU 1–3, RAM 2–12 GiB, disk 6–30 GiB")
		}
	}
	return g, nil
}

func (m model) updateFriends(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.busy {
		return m, nil
	}
	f := &m.friends
	k := key.String()
	if f.editing {
		switch k {
		case "esc":
			f.editing = false
			f.problem = ""
		case "enter":
			g, err := parseFriend(f.input)
			if err != nil {
				f.problem = err.Error()
				return m, nil
			}
			g.sshArgs, g.hostAccount = f.host.sshArgs, f.host.hostAccount
			f.selected, f.editing, f.confirm, f.problem = g, false, "Create", ""
		default:
			f.input, f.cursor, _ = editSingleLine(f.input, f.cursor, key, 320)
		}
		return m, nil
	}
	if f.confirm != "" {
		if k == "y" {
			if f.confirm == "Create" {
				m.cfg = f.selected.config(m.cfg)
			}
			return m.friendAction(f.confirm)
		}
		if k == "esc" {
			if f.confirm == "Create" {
				f.selected = incusProvider{}
				f.editing = true
			}
			f.confirm = ""
		}
		return m, nil
	}
	items := f.items()
	switch k {
	case "esc":
		if f.selected.ID != "" {
			f.selected = incusProvider{}
			f.pos = 0
			return m.friendAction("Refresh")
		}
		return m.oraclePicker(), nil
	case "a":
		return m.oraclePicker(), nil
	case "q":
		return m, tea.Quit
	case "r":
		m.screen, m.busy, m.statusText = screenLoading, true, "Checking account"
		return m, m.checkSession()
	case "up", "k":
		f.pos = (f.pos + len(items) - 1) % len(items)
	case "down", "j":
		f.pos = (f.pos + 1) % len(items)
	case "enter":
		f.problem, f.notice = "", ""
		if f.selected.ID == "" && f.pos < len(f.list) {
			f.selected, f.pos = f.list[f.pos], 0
			m.cfg = f.selected.config(m.cfg)
			return m, nil
		}
		action := items[f.pos]
		switch action {
		case "+ Create server":
			f.editing, f.input, f.cursor = true, "", 0
		case "Delete", "Rebuild", "Prepare host", "Resume setup":
			f.confirm = action
		case "Pi", "Picogram", "Shell":
			m.external = map[string]externalAction{"Pi": externalPi, "Picogram": externalPicogram, "Shell": externalSSH}[action]
			return m, tea.Quit
		default:
			return m.friendAction(action)
		}
	}
	return m, nil
}

func (m model) friendAction(action string) (tea.Model, tea.Cmd) {
	m.busy, m.statusText = true, action
	m.friends.confirm, m.friends.notice, m.friends.problem = "", "", ""
	g, c := m.friends.selected, m.cfg
	return m, func() tea.Msg {
		msg := friendResult{action: action, cfg: c}
		var r commandResult
		switch action {
		case "Refresh":
			msg.list, msg.err = m.friends.host.listFriends()
		case "Create", "Resume setup":
			if _, err := ensureGitHubLogin(); err != nil {
				msg.err = err
				break
			}
			msg.cfg, _, r, msg.err = runProvisionStep(stepVM, c, "")
		case "Prepare host":
			r, msg.err = m.friends.host.host("prepare")
		case "Backup":
			r, msg.err = runRemoteBash(c, 15*time.Minute, "/usr/local/bin/backup-web")
		case "Rebuild":
			if c.Repo == "" {
				msg.err = errors.New("No local repo binding; refusing to rebuild")
				break
			}
			if _, err := ensureGitHubLogin(); err != nil {
				msg.err = err
				break
			}
			switch result := rebuildCmd(c, "")().(type) {
			case actionDoneMsg:
				msg.err, r.Stderr = result.err, result.output
			case rebuildReadyMsg:
				msg.cfg, _, r, msg.err = runProvisionStep(stepVM, c, "")
			}
		case "Delete":
			r, msg.err = g.removeVM(c)
		case "Start", "Stop":
			r, msg.err = g.power(c, strings.ToLower(action))
		case "Restart":
			r, msg.err = g.power(c, "reset")
		case "Publish HTTPS":
			r, msg.err = g.host("publish")
		default:
			msg.cfg, _, r, msg.err = runProvisionStep(stepName(action), c, "")
		}
		if msg.err != nil && r.Stderr != "" {
			msg.err = fmt.Errorf("%w: %s", msg.err, r.Stderr)
		}
		return msg
	}
}

func (m model) friendDone(msg friendResult) (tea.Model, tea.Cmd) {
	m.busy, m.cfg = false, msg.cfg
	f := &m.friends
	f.pos = 0
	if msg.err != nil {
		if msg.action == "Refresh" {
			ip := m.state.StaticIP
			m = m.oraclePicker()
			m.oracle.problem = "Could not list friend servers on " + ip + ": " + msg.err.Error()
			return m, nil
		}
		f.problem = msg.action + ": " + msg.err.Error()
		if f.selected.Status == "New" {
			f.selected = incusProvider{}
			f.problem += "\nPress R to check for a partially created server before retrying."
		}
		if errors.Is(msg.err, errGitHubAuthRequired) {
			f.problem = "Sign in locally with gh auth login, then retry."
		}
		return m, nil
	}
	switch msg.action {
	case "Refresh":
		f.list = msg.list
		id := f.selected.ID
		f.selected = incusProvider{}
		for _, g := range f.list {
			if g.ID == id {
				f.selected = g
				m.cfg = g.config(m.cfg)
			}
		}
	case "Create", "Resume setup", "Rebuild":
		f.selected.Status = "Running"
		return m.friendAction(string(stepSystem))
	case string(stepSystem):
		return m.friendAction(string(stepPi))
	case string(stepPi):
		return m.friendAction(string(stepGitHub))
	case string(stepGitHub):
		return m.friendAction(string(stepWeb))
	case string(stepWeb):
		return m.friendAction(string(stepVerify))
	case string(stepVerify):
		return m.friendAction("Publish HTTPS")
	case "Publish HTTPS":
		f.notice = "HTTPS configured · open Picogram to connect"
	case "Backup":
		f.notice = "Backup complete"
	default:
		return m.friendAction("Refresh")
	}
	return m, nil
}
