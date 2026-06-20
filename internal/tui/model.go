// Package tui is a tmux-friendly Bubble Tea v2 control panel for the datagen
// daemon. It is a thin client of the daemon's control API (package client) and
// holds no engine logic of its own: every action maps to a single API call.
package tui

import (
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"

	"github.com/austin/datagen/internal/apitypes"
	"github.com/austin/datagen/internal/client"
)

// focus tracks which panel keyboard input is steering.
type focus int

const (
	focusScenarios focus = iota
	focusFaults
)

// refreshInterval is how often we re-poll status + scenarios + faults so that
// external changes (an agent driving the daemon) surface in the UI.
const refreshInterval = 2 * time.Second

// streamBackoff is the pause between SSE reconnect attempts.
const streamBackoff = 1500 * time.Millisecond

// Knob adjustment steps.
const (
	stepRPS       = 1.0
	stepSampling  = 0.05
	stepErrorInt  = 0.5
	stepIntensity = 0.5
)

// ---- Messages pushed into Update ----

// statsMsg carries a fresh SSE stats snapshot.
type statsMsg apitypes.Stats

// streamDownMsg signals the SSE stream dropped (informational; the goroutine
// reconnects on its own).
type streamDownMsg struct{ err error }

// refreshMsg is the result of a periodic poll of status/scenarios/faults.
type refreshMsg struct {
	status    apitypes.Status
	statusErr error
	scenarios []apitypes.ScenarioInfo
	scenErr   error
	faults    []apitypes.Fault
	faultErr  error
}

// tickMsg fires on the refresh timer.
type tickMsg time.Time

// actionErrMsg surfaces an error from a one-shot command (start/stop/setknobs/etc.).
type actionErrMsg struct{ err error }

// Model is the Bubble Tea model for the control panel.
type Model struct {
	addr   string
	client *client.Client

	width  int
	height int
	ready  bool // set once the first WindowSizeMsg arrives

	focus focus
	keys  keyMap

	// Live state mirrored from the daemon.
	status    apitypes.Status
	statusErr error
	stats     apitypes.Stats
	haveStats bool

	// Components.
	scenList  list.Model
	faultList list.Model
	scenDel   *rowDelegate
	faultDel  *rowDelegate
	help      help.Model

	// Theme switcher modal.
	showThemes  bool // modal is open
	themeIdx    int  // committed theme (themes[themeIdx])
	themeCursor int  // highlighted theme while the modal is open

	// streamErr is the last stream error (nil while connected).
	streamErr error
	// lastErr is a transient action error shown in the footer.
	lastErr error

	quitting bool
}

// New builds a Model. The stats stream goroutine is wired up separately in Run
// once the Program exists (so it can call program.Send).
func New(addr string, c *client.Client) *Model {
	scenDel := &rowDelegate{focused: true, nameWidth: 16}
	faultDel := &rowDelegate{nameWidth: 20}

	return &Model{
		addr:      addr,
		client:    c,
		focus:     focusScenarios,
		keys:      newKeyMap(),
		scenList:  newPanelList(scenDel),
		faultList: newPanelList(faultDel),
		scenDel:   scenDel,
		faultDel:  faultDel,
		help:      help.New(),
	}
}

// newPanelList builds a list stripped down to just rows + cursor: no title,
// status bar, pagination, help, or filtering. The surrounding bordered panel
// supplies the chrome.
func newPanelList(d list.ItemDelegate) list.Model {
	l := list.New(nil, d, 0, 0)
	l.SetShowTitle(false)
	l.SetShowStatusBar(false)
	l.SetShowPagination(false)
	l.SetShowHelp(false)
	l.SetFilteringEnabled(false)
	return l
}

// Init kicks off the first poll and the refresh ticker.
func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.refreshCmd(), m.tickCmd())
}

// tickCmd schedules the next periodic refresh.
func (m *Model) tickCmd() tea.Cmd {
	return tea.Tick(refreshInterval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// refreshCmd polls status, scenarios, and faults in one command.
func (m *Model) refreshCmd() tea.Cmd {
	c := m.client
	return func() tea.Msg {
		var msg refreshMsg
		msg.status, msg.statusErr = c.Status()
		msg.scenarios, msg.scenErr = c.Scenarios()
		msg.faults, msg.faultErr = c.Faults()
		return msg
	}
}

// selectedScenario returns the currently highlighted scenario, if any.
func (m *Model) selectedScenario() (apitypes.ScenarioInfo, bool) {
	it, ok := m.scenList.SelectedItem().(scenarioItem)
	if !ok {
		return apitypes.ScenarioInfo{}, false
	}
	return it.ScenarioInfo, true
}

// selectedFault returns the currently highlighted fault, if any.
func (m *Model) selectedFault() (apitypes.Fault, bool) {
	it, ok := m.faultList.SelectedItem().(faultItem)
	if !ok {
		return apitypes.Fault{}, false
	}
	return it.Fault, true
}

// setScenarios replaces the scenario list items, preserving the cursor.
func (m *Model) setScenarios(scs []apitypes.ScenarioInfo) {
	items := make([]list.Item, len(scs))
	for i, sc := range scs {
		items[i] = scenarioItem{sc}
	}
	m.scenList.SetItems(items)
}

// setFaults replaces the fault list items, preserving the cursor.
func (m *Model) setFaults(fs []apitypes.Fault) {
	items := make([]list.Item, len(fs))
	for i, f := range fs {
		items[i] = faultItem{f}
	}
	m.faultList.SetItems(items)
}
