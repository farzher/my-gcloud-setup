package main

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"time"
)

const (
	appName = "cloud"

	vmName      = "server"
	networkName = "cloud-net"
	subnetName  = "cloud-subnet"
	firewall    = "cloud-web"
	addressName = "cloud-ip"
	networkTag  = "cloud-web"
	adminEmail  = "stephenkamenar@gmail.com"
	githubOwner = "farzher"

	gcloudURL = "https://cloud.google.com/sdk/docs/install"
)

type screen int

const (
	screenProvider screen = iota
	screenFriends
	screenLoading
	screenNeedGcloud
	screenAccount
	screenBilling
	screenBillingPick
	screenLocation
	screenServer
	screenConfirm
	screenDetails
)

type confirmKind int

const (
	confirmNone confirmKind = iota
	confirmRebuild
	confirmDestroy
	confirmResize
)

type model struct {
	screen screen
	width  int
	height int
	frame  int
	page   int // First visible row, one-based; zero follows keyboard focus.

	cfg               config
	state             cloudState
	providerChoice    providerChoice
	friends           friendMenu
	oracle            oracleSession
	oracleAccount     oracleAccount
	oracleAccounts    []oracleAccount
	oracleSetupRegion string
	oracleShare       *oracleShare
	oracleLabel       string
	oracleCursor      int
	regionPicker      *oracleRegionPicker
	capacity          *capacityPreview
	retryAt           time.Time

	billingID       string
	billingPos      int
	billingSetupPos int
	accountPos      int
	locationPos     int

	otherVMs      []existingVM
	otherVMCount  int
	vmScanAccount string
	vmScanBusy    bool
	vmWarningAck  bool

	editingSite bool
	siteInput   string
	siteCursor  int
	siteError   string

	portPrompt *portPrompt

	editingDomain bool
	domainInput   string
	domainCursor  int
	domainError   string

	steps              provisionPlan
	stepIndex          int
	busy               bool
	refreshing         bool
	servicesRefreshing bool
	cloudLoaded        bool
	servicesLoaded     bool
	autoRoute          bool
	external           externalAction

	menu    []string
	menuPos int

	confirm    confirmKind
	confirmPos int

	lastErr      error
	lastOutput   string
	lastCommand  string
	returnScreen screen
	statusText   string
}

type tickMsg time.Time

type vmScanMsg struct {
	account string
	vms     []existingVM
	count   int
}

type stepDoneMsg struct {
	index   int
	cfg     config
	detail  string
	output  string
	command string
	err     error
}

type authDoneMsg struct{ err error }

type actionDoneMsg struct {
	name   string
	cfg    config
	output string
	err    error
}

type rebuildReadyMsg struct {
	cfg       config
	billingID string
}

type renameDoneMsg struct {
	cfg    config
	output string
	err    error
}

type browserDoneMsg struct{ err error }

type billingActionMsg struct {
	status  string
	refresh bool
	err     error
}

var (
	accent = lipgloss.Color("#62DDCF")
	green  = lipgloss.Color("#8CDEAA")
	yellow = lipgloss.Color("#F2C77E")
	red    = lipgloss.Color("#FF909A")
	muted  = lipgloss.Color("#97A6BC")
	bright = lipgloss.Color("#EAF0FA")

	edge          = lipgloss.Color("#45546C")
	trackStyle    = lipgloss.NewStyle().Foreground(edge)
	selectedStyle = lipgloss.NewStyle().Background(lipgloss.Color("#173A40")).Foreground(accent).Bold(true)
	titleStyle    = lipgloss.NewStyle().Bold(true).Foreground(bright)
	accentStyle   = lipgloss.NewStyle().Foreground(accent).Bold(true)
	mutedStyle    = lipgloss.NewStyle().Foreground(muted)
	goodStyle     = lipgloss.NewStyle().Foreground(green)
	warnStyle     = lipgloss.NewStyle().Foreground(yellow)
	badStyle      = lipgloss.NewStyle().Foreground(red)
)

func initialModel(cfg config) model {
	cfg.provider = nil
	cfg.Account, cfg.Project, cfg.Repo = "", "", ""
	return model{screen: screenProvider, cfg: cfg, autoRoute: true}
}

func resumedModel(m model) model {
	if m.screen == screenFriends {
		m.external = externalNone
		return m
	}
	m.screen = screenServer
	m.external = externalNone
	m.busy = false
	// Keep the last dashboard visible while the session and VM are rechecked.
	m.refreshing = true
	m.servicesRefreshing = false
	m.autoRoute = true
	m.steps = nil
	m.lastErr, m.lastOutput, m.lastCommand = nil, "", ""
	m.statusText = "Refreshing"
	m.syncMenu()
	return m
}

func (m model) Init() tea.Cmd {
	if m.screen == screenProvider || m.screen == screenFriends {
		return tick()
	}
	return tea.Batch(m.checkSession(), tick())
}

func tick() tea.Cmd {
	return tea.Tick(120*time.Millisecond, func(t time.Time) tea.Msg { return tickMsg(t) })
}
