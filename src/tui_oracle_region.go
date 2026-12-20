package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Commercial realm (oc1) from the OCI SDK's REGION_REALMS.
var oracleRegions = []string{
	"af-casablanca-1",
	"af-johannesburg-1",
	"ap-batam-1",
	"ap-chuncheon-1",
	"ap-delhi-1",
	"ap-hyderabad-1",
	"ap-kulai-2",
	"ap-melbourne-1",
	"ap-mumbai-1",
	"ap-osaka-1",
	"ap-seoul-1",
	"ap-singapore-1",
	"ap-singapore-2",
	"ap-sydney-1",
	"ap-tokyo-1",
	"ca-montreal-1",
	"ca-toronto-1",
	"eu-amsterdam-1",
	"eu-frankfurt-1",
	"eu-madrid-1",
	"eu-madrid-3",
	"eu-marseille-1",
	"eu-milan-1",
	"eu-paris-1",
	"eu-stockholm-1",
	"eu-turin-1",
	"eu-zurich-1",
	"il-jerusalem-1",
	"me-abudhabi-1",
	"me-dubai-1",
	"me-jeddah-1",
	"me-riyadh-1",
	"mx-monterrey-1",
	"mx-queretaro-1",
	"sa-bogota-1",
	"sa-santiago-1",
	"sa-saopaulo-1",
	"sa-valparaiso-1",
	"sa-vinhedo-1",
	"uk-cardiff-1",
	"uk-london-1",
	"us-ashburn-1",
	"us-chicago-1",
	"us-phoenix-1",
	"us-saltlake-2",
	"us-sanjose-1",
}

type oracleRegionPicker struct {
	query       string
	cursor, pos int
}

func (p oracleRegionPicker) matches() []string {
	query := strings.ReplaceAll(strings.ToLower(p.query), " ", "")
	var matches []string
	for _, region := range oracleRegions {
		if strings.Contains(region, query) {
			matches = append(matches, region)
		}
	}
	return matches
}

func (m model) renderOracleRegion() string {
	p := m.regionPicker
	regions := p.matches()
	body := m.header() + "\n\n" + titleStyle.Render("Oracle Cloud · Home region") + "\n" +
		mutedStyle.Render("Use the home region shown in your Oracle account.") + "\n\n" +
		"Search  " + renderTextInput(p.query, p.cursor) + "\n\n"
	if len(regions) == 0 {
		return body + warnStyle.Render("No matches. Try a city or region code.") + "\n\n" + hintLine("Backspace", "edit", "Esc", "cancel")
	}
	rows := min(len(regions), max(1, min(8, m.height-11)))
	start := max(0, min(p.pos-rows/2, len(regions)-rows))
	for i := start; i < start+rows; i++ {
		body += m.choiceLine(regions[i], i == p.pos) + "\n"
	}
	return body + "\n" + mutedStyle.Render(fmt.Sprintf("%d of %d   ", p.pos+1, len(regions))) +
		hintLine("↑↓", "move", "Enter", "select", "Esc", "cancel")
}

func (m model) updateOracleRegion(key tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	p := m.regionPicker
	regions := p.matches()
	switch key.String() {
	case "esc":
		m.regionPicker = nil
	case "up":
		p.pos = max(0, p.pos-1)
	case "down":
		p.pos = max(0, min(len(regions)-1, p.pos+1))
	case "enter":
		if len(regions) > 0 {
			m.regionPicker = nil
			if err := m.rememberOracleRegion(regions[p.pos]); err != nil {
				return m.showError(screenAccount, err, err.Error())
			}
		}
	default:
		var changed bool
		p.query, p.cursor, changed = editSingleLine(p.query, p.cursor, key, 32)
		if changed {
			p.pos = 0
		}
	}
	return m, nil
}

// This preference only selects the login endpoint, never the deployment region.
func (m *model) rememberOracleRegion(region string) error {
	if region == m.cfg.OracleLoginRegion {
		return nil
	}
	cfg := m.cfg
	cfg.OracleLoginRegion = region
	if err := saveConfig(cfg); err != nil {
		return err
	}
	m.cfg = cfg
	return nil
}
