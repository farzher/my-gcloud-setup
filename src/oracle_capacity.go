package main

import (
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

var errHostCapacity = errors.New("no A1 capacity in eligible domains")

const capacityRetryInterval = 3 * time.Minute

// Request one size per report so the result cannot be confused with another
// configuration of the same flexible shape. A report is not a reservation.
func (c oracleClient) capacityStatus(ad string) (string, error) {
	var report struct {
		Domain string `json:"availability-domain"`
		Shapes []struct {
			Shape  string `json:"instance-shape"`
			Status string `json:"availability-status"`
			Count  *int   `json:"available-count"`
		} `json:"shape-availabilities"`
	}
	shape := fmt.Sprintf(`[{"instanceShape":%q,"instanceShapeConfig":%s}]`, oracleShape, c.shapeConfig())
	if err := c.call(&report, "compute", "compute-capacity-report", "create", "--compartment-id", c.tenancy, "--availability-domain", ad, "--shape-availabilities", shape); err != nil {
		return "Unknown", err
	}
	if report.Domain == ad && len(report.Shapes) == 1 && report.Shapes[0].Shape == oracleShape {
		r := report.Shapes[0]
		switch r.Status {
		case "AVAILABLE":
			if r.Count == nil || *r.Count > 0 {
				return "Available", nil
			}
		case "OUT_OF_HOST_CAPACITY":
			return "Full", nil
		case "HARDWARE_NOT_SUPPORTED":
			return "Unsupported", nil
		}
	}
	return "Unknown", fmt.Errorf("cannot verify OCI A1 capacity in %s", ad)
}

func (c oracleClient) launchAvailable(s oracleInventory) (string, error) {
	full := false
	for _, ad := range s.eligibleDomains {
		status, err := c.capacityStatus(ad)
		if err != nil {
			return "", err
		}
		switch status {
		case "Unsupported":
			continue
		case "Available":
			id, err := c.launch(s.subnet.ID, ad)
			// Only a definite capacity rejection is safe to retry elsewhere.
			if !errors.Is(err, errHostCapacity) {
				return id, err
			}
		}
		full = true
	}
	if full {
		return "", errHostCapacity
	}
	return "", fmt.Errorf("A1 is unsupported in all quota-eligible domains")
}

type capacityPreview struct {
	table string
}

type capacityDoneMsg struct {
	request *capacityPreview
	table   string
}

func (m *model) checkCapacity(c oracleClient) tea.Cmd {
	request := &capacityPreview{}
	m.capacity = request
	return func() tea.Msg {
		var table strings.Builder
		fmt.Fprintf(&table, "%-17s %-12s %s\n", "Host capacity", "Standard", "Enhanced")
		for _, ad := range c.domains {
			c.enhanced = false
			standard, _ := c.capacityStatus(ad)
			c.enhanced = true
			enhanced, _ := c.capacityStatus(ad)
			fmt.Fprintf(&table, "%-17s %-12s %s\n", ad, standard, enhanced)
		}
		return capacityDoneMsg{request, table.String()}
	}
}
