package tui

import (
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"

	"github.com/austin/datagen/internal/apitypes"
)

// Update handles all incoming messages.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.ready = true
		m.layout()
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case tickMsg:
		// Re-poll, then schedule the next tick.
		return m, tea.Batch(m.refreshCmd(), m.tickCmd())

	case refreshMsg:
		m.statusErr = msg.statusErr
		if msg.statusErr == nil {
			m.status = msg.status
		}
		if msg.scenErr == nil {
			m.setScenarios(msg.scenarios)
		}
		if msg.faultErr == nil {
			m.setFaults(msg.faults)
		}
		m.layout()
		return m, nil

	case statsMsg:
		m.stats = apitypes.Stats(msg)
		m.haveStats = true
		m.streamErr = nil
		m.layout()
		return m, nil

	case streamDownMsg:
		m.streamErr = msg.err
		return m, nil

	case actionErrMsg:
		m.lastErr = msg.err
		return m, nil
	}

	return m, nil
}

func (m *Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	// The theme modal captures all input while open.
	if m.showThemes {
		return m.handleThemeKey(msg)
	}

	// Any keypress clears a stale transient error.
	m.lastErr = nil

	switch {
	case key.Matches(msg, m.keys.Theme):
		m.showThemes = true
		m.themeCursor = m.themeIdx
		return m, nil

	case key.Matches(msg, m.keys.Quit):
		// Don't cancel the Program's context here — that makes tea.Run return
		// ErrProgramKilled. The stream goroutine is torn down by Run's cancel()
		// after p.Run() returns.
		m.quitting = true
		return m, tea.Quit

	case key.Matches(msg, m.keys.Tab):
		if m.focus == focusScenarios {
			m.focus = focusFaults
		} else {
			m.focus = focusScenarios
		}
		m.scenDel.focused = m.focus == focusScenarios
		m.faultDel.focused = m.focus == focusFaults
		return m, nil

	case key.Matches(msg, m.keys.Up):
		m.focusedList().CursorUp()
		return m, nil

	case key.Matches(msg, m.keys.Down):
		m.focusedList().CursorDown()
		return m, nil
	}

	if m.focus == focusScenarios {
		return m, m.handleScenarioKey(msg)
	}
	return m, m.handleFaultKey(msg)
}

// handleThemeKey drives the theme modal. Moving the cursor previews the theme
// live (the whole dashboard re-renders behind the modal); enter commits, esc/q
// reverts to the committed theme and closes.
func (m *Model) handleThemeKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch {
	case msg.String() == "ctrl+c":
		m.quitting = true
		return m, tea.Quit

	case key.Matches(msg, m.keys.Up):
		if m.themeCursor > 0 {
			m.themeCursor--
			applyTheme(themes[m.themeCursor])
		}

	case key.Matches(msg, m.keys.Down):
		if m.themeCursor < len(themes)-1 {
			m.themeCursor++
			applyTheme(themes[m.themeCursor])
		}

	case msg.String() == "enter":
		m.themeIdx = m.themeCursor
		m.showThemes = false

	case msg.String() == "esc", msg.String() == "q":
		applyTheme(themes[m.themeIdx])
		m.showThemes = false
	}
	return m, nil
}

// focusedList returns the list the cursor keys currently steer.
func (m *Model) focusedList() *list.Model {
	if m.focus == focusScenarios {
		return &m.scenList
	}
	return &m.faultList
}

// handleScenarioKey maps scenario-panel keys to API calls.
func (m *Model) handleScenarioKey(msg tea.KeyPressMsg) tea.Cmd {
	info, ok := m.selectedScenario()
	if !ok {
		return nil
	}

	switch msg.String() {
	case "s":
		return m.startCmd(info)
	case "x":
		return m.stopCmd(info.Name)

	case "+", "=": // '=' is the unshifted '+' key; accept both.
		return m.adjustKnob(info, knobRPS, stepRPS)
	case "-", "_":
		return m.adjustKnob(info, knobRPS, -stepRPS)

	case "]":
		return m.adjustKnob(info, knobSampling, stepSampling)
	case "[":
		return m.adjustKnob(info, knobSampling, -stepSampling)

	case "e":
		return m.adjustKnob(info, knobErrorInt, stepErrorInt)
	case "E":
		return m.adjustKnob(info, knobErrorInt, -stepErrorInt)

	case "d":
		return m.toggleDiurnal(info)
	}
	return nil
}

// handleFaultKey maps fault-panel keys to API calls.
func (m *Model) handleFaultKey(msg tea.KeyPressMsg) tea.Cmd {
	f, ok := m.selectedFault()
	if !ok {
		return nil
	}
	switch msg.String() {
	case " ", "enter":
		return m.toggleFault(f)
	case ">", ".":
		return m.adjustFaultIntensity(f, stepIntensity)
	case "<", ",":
		return m.adjustFaultIntensity(f, -stepIntensity)
	}
	return nil
}

// ---- Knob plumbing ----

type knobKind int

const (
	knobRPS knobKind = iota
	knobSampling
	knobErrorInt
)

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// adjustKnob mutates one knob. If the scenario is running we PATCH it on the
// daemon; if it is stopped we only update the locally displayed knobs so that a
// subsequent start uses them.
func (m *Model) adjustKnob(info apitypes.ScenarioInfo, kind knobKind, delta float64) tea.Cmd {
	patch := apitypes.KnobsPatch{}
	next := info.Knobs

	switch kind {
	case knobRPS:
		v := clamp(info.Knobs.RPS+delta, 0, 1e9)
		next.RPS = v
		patch.RPS = &v
	case knobSampling:
		v := clamp(info.Knobs.SamplingRate+delta, 0, 1)
		next.SamplingRate = v
		patch.SamplingRate = &v
	case knobErrorInt:
		v := clamp(info.Knobs.ErrorIntensity+delta, 0, 1e9)
		next.ErrorIntensity = v
		patch.ErrorIntensity = &v
	}

	// Reflect locally right away for snappy feedback; the next refresh confirms.
	info.Knobs = next
	m.scenList.SetItem(m.scenList.Index(), scenarioItem{info})

	// Persist to the daemon. This works for stopped scenarios too: the engine
	// remembers the knobs so a subsequent start uses them (and the periodic
	// refresh echoes them back instead of reverting to defaults).
	name := info.Name
	c := m.client
	return func() tea.Msg {
		if _, err := c.SetKnobs(name, patch); err != nil {
			return actionErrMsg{err}
		}
		return nil
	}
}

func (m *Model) toggleDiurnal(info apitypes.ScenarioInfo) tea.Cmd {
	v := !info.Knobs.Diurnal
	info.Knobs.Diurnal = v
	m.scenList.SetItem(m.scenList.Index(), scenarioItem{info})
	name := info.Name
	c := m.client
	return func() tea.Msg {
		if _, err := c.SetKnobs(name, apitypes.KnobsPatch{Diurnal: &v}); err != nil {
			return actionErrMsg{err}
		}
		return nil
	}
}

// ---- One-shot scenario/fault commands ----

func (m *Model) startCmd(info apitypes.ScenarioInfo) tea.Cmd {
	name := info.Name
	knobs := info.Knobs // start with the knobs currently shown
	c := m.client
	return func() tea.Msg {
		if _, err := c.Start(name, &knobs); err != nil {
			return actionErrMsg{err}
		}
		return m.refreshCmd()()
	}
}

func (m *Model) stopCmd(name string) tea.Cmd {
	c := m.client
	return func() tea.Msg {
		if _, err := c.Stop(name); err != nil {
			return actionErrMsg{err}
		}
		return m.refreshCmd()()
	}
}

func (m *Model) toggleFault(f apitypes.Fault) tea.Cmd {
	enabled := !f.Enabled
	f.Enabled = enabled
	m.faultList.SetItem(m.faultList.Index(), faultItem{f})
	name := f.Name
	c := m.client
	return func() tea.Msg {
		if _, err := c.SetFault(name, apitypes.SetFaultRequest{Enabled: &enabled}); err != nil {
			return actionErrMsg{err}
		}
		return nil
	}
}

func (m *Model) adjustFaultIntensity(f apitypes.Fault, delta float64) tea.Cmd {
	v := clamp(f.Intensity+delta, 0, 1e9)
	f.Intensity = v
	m.faultList.SetItem(m.faultList.Index(), faultItem{f})
	name := f.Name
	c := m.client
	return func() tea.Msg {
		if _, err := c.SetFault(name, apitypes.SetFaultRequest{Intensity: &v}); err != nil {
			return actionErrMsg{err}
		}
		return nil
	}
}
