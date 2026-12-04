package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"monsgeek-rgb/internal/rk"

	tea "github.com/charmbracelet/bubbletea"
)

var traceOut *os.File

func trace(event string) {
	if traceOut == nil {
		if p := os.Getenv("MONSGEEK_TRACE"); p != "" {
			if f, err := os.OpenFile(p, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
				traceOut = f
			}
		}
	}
	if traceOut != nil {
		_, _ = fmt.Fprintln(traceOut, time.Now().Format("15:04:05.000"), event)
	}
}

const (
	tabLED = iota
	tabAct
)
const (
	rowMode = iota
	rowBrightness
	rowSpeed
	rowColor
	rowDazzle
	rowCount
)

const (
	aRT = iota
	aMode
	aPress
	aLift
	aRTPress
	aRTLift
	aBDZ
	aTDZ
	actRows
)

var tuiModes = func() []string {
	var ms []string
	for _, m := range rk.LedModes {
		if m != "userpicture" {
			ms = append(ms, m)
		}
	}
	return ms
}()

var tuiColors = []struct {
	name    string
	r, g, b byte
}{
	{"white", 0xFF, 0xFF, 0xFF},
	{"red", 0xFF, 0x00, 0x00},
	{"orange", 0xFF, 0xA5, 0x00},
	{"yellow", 0xFF, 0xFF, 0x00},
	{"green", 0x00, 0xFF, 0x00},
	{"cyan", 0x00, 0xFF, 0xFF},
	{"blue", 0x00, 0x00, 0xFF},
	{"magenta", 0xFF, 0x00, 0xFF},
	{"pink", 0xFF, 0x69, 0xB4},
}

type actState struct {
	u    mmUnit
	rt   bool
	mode int
	// raw units; deadzones use 0 for "off"
	press, lift, rtpress, rtlift, bdz, tdz uint16
}

type tuiModel struct {
	kb       *rk.Keyboard
	p        *rk.LEDParams
	cur      int
	err      error
	status   string
	apply    func() error
	applyRow int
	lastKey  time.Time
	hexBuf   string

	tab    int
	act    *actState
	actErr error
}

func newTUI(kb *rk.Keyboard) (*tuiModel, error) {
	p, err := kb.GetLED()
	if err != nil {
		return nil, err
	}
	m := &tuiModel{kb: kb, p: p}
	t, err := kb.GetTriggers()
	if err != nil {
		m.actErr = err
		return m, nil
	}
	u, err := mmUnitFor(kb)
	if err != nil {
		return nil, err
	}
	k := 0
	for i, v := range t.Press {
		if v != 0 {
			k = i
			break
		}
	}
	a := &actState{
		u:       u,
		rt:      t.Modes[k]&rk.RTFlag != 0,
		press:   t.Press[k],
		lift:    t.Lift[k],
		rtpress: t.RTPress[k],
		rtlift:  t.RTLift[k],
		bdz:     t.BottomDeadzone[k],
		tdz:     t.TopDeadzone[k],
	}
	for i, km := range rk.KeyModes {
		if km.Code == rk.BaseMode(t.Modes[k]) {
			a.mode = i
			break
		}
	}
	m.act = a
	return m, nil
}

func (m *tuiModel) Init() tea.Cmd { return nil }

func (m *tuiModel) rows() int {
	if m.tab == tabAct {
		return actRows
	}
	return rowCount
}

func (m *tuiModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		trace("key " + msg.String())
		if m.hexEdit(msg) {
			return m, nil
		}
		switch msg.String() {
		case "ctrl+c", "q":
			return m, tea.Quit
		case "enter":
			m.commit()
		case "up", "k":
			if m.repeatOK() {
				m.cur = (m.cur + m.rows() - 1) % m.rows()
			}
		case "down", "j":
			if m.repeatOK() {
				m.cur = (m.cur + 1) % m.rows()
			}
		case "tab":
			if m.act != nil {
				m.tab = 1 - m.tab
				m.cur = 0
			}
		case "left", "h":
			if m.repeatOK() {
				m.adjust(-1)
			}
		case "right", "l", " ":
			if m.repeatOK() {
				m.adjust(1)
			}
		}
	}
	return m, nil
}

// The keyboard repeats a held arrow every 40ms, which races the selection.
// Only taps step: an event closer than freshGap to the previous one is a
// hold repeat and is dropped, so holding moves exactly one step.
const freshGap = 60 * time.Millisecond

func (m *tuiModel) adjust(dir int) {
	m.status = ""
	if m.tab == tabAct {
		m.adjustAct(dir)
	} else {
		m.adjustLED(dir)
	}
}

func (m *tuiModel) repeatOK() bool {
	now := time.Now()
	fresh := now.Sub(m.lastKey) >= freshGap
	m.lastKey = now
	return fresh
}

func (m *tuiModel) hexEdit(msg tea.KeyMsg) bool {
	if m.tab != tabLED || m.cur != rowColor {
		return false
	}
	s := msg.String()
	r := msg.Runes
	switch {
	case len(r) == 1 && isHex(r[0]) && len(m.hexBuf) < 6:
		m.hexBuf += strings.ToUpper(s)
		if len(m.hexBuf) == 6 {
			m.hexDone()
		}
		return true
	case s == "backspace" && m.hexBuf != "":
		m.hexBuf = m.hexBuf[:len(m.hexBuf)-1]
		return true
	case s == "escape":
		m.hexBuf = ""
		return true
	}
	m.hexBuf = ""
	return false
}

func isHex(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F'
}

func (m *tuiModel) hexDone() {
	v, _ := strconv.ParseUint(m.hexBuf, 16, 32) // buffer holds validated hex only
	m.p.R, m.p.G, m.p.B = byte(v>>16), byte(v>>8), byte(v)
	m.status = ""
	snap := *m.p
	m.setApply(ledApply, func() error { return m.kb.SetLED(&snap) })
	m.hexBuf = ""
}

func colorName(r, g, b byte) string {
	for _, c := range tuiColors {
		if c.r == r && c.g == g && c.b == b {
			return c.name
		}
	}
	return ""
}

func (m *tuiModel) adjustLED(dir int) {
	p := m.p
	switch m.cur {
	case rowMode:
		idx := modeIndex(p.Mode)
		idx = (idx + len(tuiModes) + dir) % len(tuiModes)
		p.Mode = modeNumber(tuiModes[idx])
	case rowBrightness:
		p.Brightness = clampStep(p.Brightness, dir, rk.BrightnessMax)
	case rowSpeed:
		p.Speed = clampStep(p.Speed, dir, rk.SpeedMax)
	case rowColor:
		idx := colorIndex(p.R, p.G, p.B)
		idx = (idx + len(tuiColors) + dir) % len(tuiColors)
		p.R, p.G, p.B = tuiColors[idx].r, tuiColors[idx].g, tuiColors[idx].b
	case rowDazzle:
		p.Dazzle = !p.Dazzle
	}
	snap := *p
	m.setApply(ledApply, func() error { return m.kb.SetLED(&snap) })
}

func (m *tuiModel) adjustAct(dir int) {
	a := m.act
	switch m.cur {
	case aRT:
		a.rt = !a.rt
		rt := a.rt
		m.setApply(aRT, func() error { return m.kb.SetRapidTriggerAll(rt) })
	case aMode:
		a.mode = (a.mode + len(rk.KeyModes) + dir) % len(rk.KeyModes)
		code := rk.KeyModes[a.mode].Code
		m.setApply(aMode, func() error { return m.kb.SetKeyModeAll(code) })
	default:
		v := a.value(m.cur)
		minV := uint16(1)
		if m.cur == aBDZ || m.cur == aTDZ {
			minV = 0
		}
		*v = clampRaw(*v, dir, minV, uint16(4*a.u.factor))
		m.setApply(m.cur, m.applyAct(m.cur))
	}
}

func (a *actState) value(row int) *uint16 {
	switch row {
	case aPress:
		return &a.press
	case aLift:
		return &a.lift
	case aRTPress:
		return &a.rtpress
	case aRTLift:
		return &a.rtlift
	case aBDZ:
		return &a.bdz
	case aTDZ:
		return &a.tdz
	}
	return nil
}

func (m *tuiModel) applyAct(row int) func() error {
	kb, a := m.kb, m.act
	switch row {
	case aPress:
		v := a.press
		return func() error { _, err := kb.SetActuationAll(v); return err }
	case aLift:
		v := a.lift
		return func() error { _, err := kb.SetReleaseAll(v); return err }
	case aRTPress:
		v := a.rtpress
		return func() error { _, err := kb.SetRTPressAll(v); return err }
	case aRTLift:
		v := a.rtlift
		return func() error { _, err := kb.SetRTLiftAll(v); return err }
	case aBDZ:
		v := a.bdz
		return func() error { _, err := kb.SetBottomDeadzoneAll(v); return err }
	case aTDZ:
		v := a.tdz
		return func() error { _, err := kb.SetTopDeadzoneAll(v); return err }
	}
	return nil
}

// -1 must not collide with act row ids 0..7.
const ledApply = -1

func (m *tuiModel) commit() {
	if m.apply == nil {
		return
	}
	if err := m.apply(); err != nil {
		m.err, m.status = err, ""
		return
	}
	m.apply, m.applyRow, m.err = nil, 0, nil
	m.status = "applied"
}

// A different row chains after the pending write, so two rows changed
// before one commit both apply.
func (m *tuiModel) setApply(row int, apply func() error) {
	if m.apply != nil && m.applyRow != row {
		prev, next := m.apply, apply
		apply = func() error {
			if err := prev(); err != nil {
				return err
			}
			return next()
		}
	}
	m.apply, m.applyRow = apply, row
}

func modeIndex(mode byte) int {
	for i, name := range tuiModes {
		if name == rk.LedModes[mode] {
			return i
		}
	}
	return 0
}

func modeNumber(name string) byte {
	for i, m := range rk.LedModes {
		if m == name {
			return byte(i)
		}
	}
	return 0
}

func colorIndex(r, g, b byte) int {
	for i, c := range tuiColors {
		if c.r == r && c.g == g && c.b == b {
			return i
		}
	}
	return 0
}

func clampStep(v byte, dir, max int) byte {
	switch {
	case dir < 0:
		return v - min(v, 1)
	case int(v) < max:
		return v + 1
	default:
		return v
	}
}

func clampRaw(v uint16, dir int, minV, maxV uint16) uint16 {
	switch {
	case dir < 0:
		if v > minV {
			return v - 1
		}
	case v < maxV:
		return v + 1
	}
	return v
}

func bar(v byte, max int) string {
	return strings.Repeat("█", int(v)) + strings.Repeat("░", max-int(v))
}

func dz(u mmUnit, v uint16) string {
	if v == 0 {
		return "off"
	}
	return u.mm(v)
}

func (m *tuiModel) viewLED() []string {
	p := m.p
	swatch := fmt.Sprintf("\x1b[48;2;%d;%d;%dm  \x1b[0m", p.R, p.G, p.B)
	color := fmt.Sprintf("color      %s %02X%02X%02X %s", swatch, p.R, p.G, p.B, colorName(p.R, p.G, p.B))
	if m.hexBuf != "" {
		code := m.hexBuf + strings.Repeat("_", 6-len(m.hexBuf))
		color = fmt.Sprintf("color      %s %s  type hex · esc cancels", swatch, code)
	}
	return []string{
		fmt.Sprintf("mode       %s", rk.LedModes[p.Mode]),
		fmt.Sprintf("brightness %d %s", p.Brightness, bar(p.Brightness, rk.BrightnessMax)),
		fmt.Sprintf("speed      %d %s", p.Speed, bar(p.Speed, rk.SpeedMax)),
		color,
		fmt.Sprintf("dazzle     %v", p.Dazzle),
	}
}

func (m *tuiModel) viewAct() []string {
	a := m.act
	mm := a.u.mm
	return []string{
		fmt.Sprintf("rapid trigger  %v", a.rt),
		fmt.Sprintf("mode           %s", rk.KeyModes[a.mode].Name),
		fmt.Sprintf("actuation      %s", mm(a.press)),
		fmt.Sprintf("release        %s", mm(a.lift)),
		fmt.Sprintf("rt press       %s", mm(a.rtpress)),
		fmt.Sprintf("rt lift        %s", mm(a.rtlift)),
		fmt.Sprintf("bottom deadzone %s", dz(a.u, a.bdz)),
		fmt.Sprintf("top deadzone    %s", dz(a.u, a.tdz)),
	}
}

func (m *tuiModel) View() string {
	header := "MonsGeek RGB"
	if m.act != nil {
		if m.tab == tabAct {
			header = "MonsGeek RGB - LED / [actuation]"
		} else {
			header = "MonsGeek RGB - [LED] / actuation"
		}
	}

	var rows []string
	if m.tab == tabAct {
		rows = m.viewAct()
	} else {
		rows = m.viewLED()
	}

	var b strings.Builder
	b.WriteString(header + "\n\n")
	for i, row := range rows {
		cursor := "  "
		if i == m.cur {
			cursor = "> "
		}
		b.WriteString(cursor + row + "\n")
	}
	if m.tab == tabAct {
		b.WriteString("\nchanges apply to ALL keys\n")
	}
	b.WriteString("\n↑/↓ select · ←/→ change · enter apply · q quit")
	if m.act != nil {
		b.WriteString(" · tab switches page")
	}
	b.WriteString("\n")
	if m.status != "" {
		b.WriteString("\n" + m.status + "\n")
	}
	if m.err != nil {
		b.WriteString("\nerror: " + m.err.Error() + "\n")
	}
	if m.actErr != nil {
		b.WriteString("\nactuation unavailable: " + m.actErr.Error() + "\n")
	}
	return b.String()
}
