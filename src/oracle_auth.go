package main

import (
	"fmt"
	"os/exec"

	tea "charm.land/bubbletea/v2"
)

const (
	oracleProfile = "cloud-always-free-api"
	oracleCLIURL  = "https://docs.oracle.com/en-us/iaas/Content/API/SDKDocs/cliinstall.htm"
)

// OCI CLI generates and stores the private key outside the project.
func oracleLoginCmd(region string) tea.Cmd {
	cmd := exec.Command("oci", "setup", "bootstrap", "--region", region, "--profile-name", oracleProfile)
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return authDoneMsg{err} })
}

type oracleSession struct {
	client     oracleClient
	cliMissing bool
	homeRegion string
	problem    string
}

func checkOracleSession() tea.Msg {
	if !hasExecutable("oci") {
		return oracleSession{cliMissing: true}
	}
	return (oracleClient{run: runTimeout}).session()
}

func (c oracleClient) session() oracleSession {
	home, err := c.homeRegion()
	if err != nil {
		return oracleSession{problem: err.Error()}
	}
	c.region = home
	if err := c.identify(); err != nil {
		return oracleSession{problem: err.Error()}
	}
	return oracleSession{homeRegion: home, client: c}
}

// Only the initial authenticated read uses the CLI's configured region. Bind
// subsequent checks to the identified tenancy and reject region changes.
func (c oracleClient) homeRegion() (string, error) {
	var regions []struct {
		Name   string `json:"region-name"`
		Home   bool   `json:"is-home-region"`
		Status string `json:"status"`
	}
	args := []string{"iam", "region-subscription", "list"}
	if c.tenancy != "" {
		args = append(args, "--tenancy-id", c.tenancy)
	}
	if err := c.call(&regions, args...); err != nil {
		return "", err
	}
	if len(regions) != 1 || !regions[0].Home || regions[0].Name == "" || regions[0].Status != "READY" || (c.region != "" && regions[0].Name != c.region) {
		return "", fmt.Errorf("cannot verify regional usage: this app requires only the ready home region to be subscribed")
	}
	return regions[0].Name, nil
}
