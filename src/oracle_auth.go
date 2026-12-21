package main

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	tea "charm.land/bubbletea/v2"
)

const (
	oraclePrefix = "cloud-always-free-api"
	oracleCLIURL = "https://docs.oracle.com/en-us/iaas/Content/API/SDKDocs/cliinstall.htm"
)

type oracleAccount struct {
	profile, tenancy string
}

func (a oracleAccount) label() string {
	name := strings.TrimPrefix(a.profile, oraclePrefix+"-")
	if name == oraclePrefix {
		name = "Oracle"
	}
	if tenancyID.MatchString(a.tenancy) {
		return name + " · …" + a.tenancy[len(a.tenancy)-8:]
	}
	return name
}

func oracleConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return ""
	}
	return filepath.Join(home, ".oci", "config")
}

var managedProfile = regexp.MustCompile("^" + oraclePrefix + "(-[a-z0-9][a-z0-9_-]{0,23})?$")

// Read only managed section names and tenancy IDs. OCI handles credentials.
func readOracleAccounts() ([]oracleAccount, error) {
	path := oracleConfigPath()
	if path == "" {
		return nil, fmt.Errorf("cannot locate home directory for OCI credentials")
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var accounts []oracleAccount
	var current *oracleAccount
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "[") {
			current = nil
			name, _, ok := strings.Cut(line[1:], "]")
			if ok && managedProfile.MatchString(name) {
				accounts = append(accounts, oracleAccount{profile: name})
				current = &accounts[len(accounts)-1]
			}
		} else if current != nil {
			key, value, ok := strings.Cut(line, "=")
			if ok && strings.TrimSpace(key) == "tenancy" {
				current.tenancy = strings.TrimSpace(value)
			}
		}
	}
	return accounts, scanner.Err()
}

// OCI CLI generates and stores the private key outside the project.
func oracleLoginCmd(region, profile string) tea.Cmd {
	cmd := exec.Command("oci", "setup", "bootstrap", "--region", region, "--config-location", oracleConfigPath(), "--profile-name", profile)
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return authDoneMsg{err} })
}

type oracleSession struct {
	client     oracleClient
	cliMissing bool
	homeRegion string
	problem    string
}

func checkOracleSession(a oracleAccount) tea.Msg {
	if !hasExecutable("oci") {
		return oracleSession{cliMissing: true}
	}
	if !managedProfile.MatchString(a.profile) || !tenancyID.MatchString(a.tenancy) {
		return oracleSession{problem: "Check the selected OCI profile and tenancy."}
	}
	return (oracleClient{profile: a.profile, tenancy: a.tenancy, configFile: oracleConfigPath(), run: runTimeout}).session()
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
