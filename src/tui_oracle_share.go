package main

import (
	"os/exec"
	"strings"

	tea "charm.land/bubbletea/v2"
)

func (m model) renderOracleShare() string {
	s := m.oracleShare
	if s.public == "" {
		return "Friend's account label  " + renderTextInput(m.oracleLabel, m.oracleCursor) +
			"\n\nUse a short label like alex. Reuse it to resume setup.\nOnly the public key is copied. Keep the private key on this PC.\n\n" + hintLine("Enter", "copy public key", "Esc", "cancel")
	}
	body := "Label: " + m.oracleLabel + "\nFingerprint: " + s.fingerprint + "\n\n"
	if s.tenancy != "" {
		return body + "Fingerprint matched. Confirm the tenancy with your friend.\n" + s.tenancy + "\nRegion: " + s.region + "\n\n" + hintLine("Enter", "verify and save", "P", "paste again", "Esc", "cancel")
	}
	return body + "1. Send the copied public key to your friend.\n" +
		"2. On a dedicated OCI user: API Keys → Add API Key → Paste a public key.\n" +
		"3. Ask for the Configuration File Preview, not a private key.\n" +
		"4. Copy their preview, then press P.\n\n" + hintLine("C", "copy public key", "P", "paste preview", "Esc", "cancel")
}

func (m model) pasteOracleShare(text string) (tea.Model, tea.Cmd) {
	m.oracle.problem, m.statusText = "", ""
	if err := m.oracleShare.parse(text); err != nil {
		m.oracle.problem = err.Error()
	}
	return m, nil
}

func (m model) updateOracleShare(k string) (tea.Model, tea.Cmd) {
	s := *m.oracleShare
	switch k {
	case "esc":
		return m.oraclePicker(), nil
	case "c":
		cmd := exec.Command("clip")
		cmd.Stdin = strings.NewReader(s.public)
		m.oracle.problem, m.statusText = "", "Public key copied."
		if err := cmd.Run(); err != nil {
			m.oracle.problem, m.statusText = "Could not copy the public key. Press C to retry.", ""
		}
	case "p":
		data, err := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "Get-Clipboard -Raw").Output()
		if err != nil {
			m.oracle.problem = "Could not read clipboard. Paste the preview with Ctrl+V."
			return m, nil
		}
		return m.pasteOracleShare(string(data))
	case "enter":
		if s.tenancy != "" {
			profile := m.oracleAccount.profile
			m.busy, m.statusText = true, "Verifying Oracle API key and tenancy"
			return m, func() tea.Msg { return authDoneMsg{s.connect(profile)} }
		}
	}
	return m, nil
}
