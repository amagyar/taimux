package monitor

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/amagyar/taimux/internal/render"
	"github.com/amagyar/taimux/internal/tmux"
	"golang.org/x/sys/unix"
)

const (
	DefaultRefreshInterval = 500 * time.Millisecond
	doubleClickThreshold   = 450 * time.Millisecond
	statusInfoTTL          = 3 * time.Second
	statusErrorTTL         = 5 * time.Second
)

// PaneFocus identifies which pane receives wheel/arrow scroll events.
type PaneFocus int

const (
	FocusList PaneFocus = iota
	FocusPreview
	FocusEvents
)

// UIActionKind represents an external action requested by the TUI state machine.
type UIActionKind int

const (
	ActionNone UIActionKind = iota
	ActionQuit
	ActionRefresh
	ActionWatch
	ActionAttach
	ActionKill
)

// KillTarget captures the immutable identity of the session targeted by Ctrl+K.
type KillTarget struct {
	Namespace string
	SessionID string
	Name      string
	Badge     string
}

// UIAction is returned by UIState.HandleInput when the runner must act.
type UIAction struct {
	Kind   UIActionKind
	Target KillTarget
}

type layoutMetrics struct {
	width        int
	height       int
	bodyTop      int
	bodyHeight   int
	sidebarWidth int
	detailLeft   int
	detailWidth  int
	previewTop   int
	previewRows  int
	eventsTop    int
	eventsRows   int
	// rowToSession maps screen row index (0-based) to index in Snapshot.Sessions, or -1.
	rowToSession map[int]int
}

// UIState holds the pure, unit-testable state of the `taimux top` TUI.
type UIState struct {
	ExplicitNamespace string
	Snapshot          BoardSnapshot
	Selected          SessionKey
	ListScroll        int
	EventsOpen        bool
	EventsScroll      int
	Zoom              bool
	PanCol            int
	PanRow            int
	Focus             PaneFocus
	HelpOpen          bool
	KillConfirm       *KillTarget
	StatusMsg         string
	StatusIsErr       bool
	StatusExpiresAt   time.Time
	Width             int
	Height            int

	lastClickTime time.Time
	lastClickKey  SessionKey
	lastLayout    layoutMetrics
}

// NewUIState initializes a UIState with sensible defaults.
func NewUIState(explicitNamespace string, width, height int) *UIState {
	if width <= 0 {
		width = 100
	}
	if height <= 0 {
		height = 30
	}
	return &UIState{
		ExplicitNamespace: explicitNamespace,
		Width:             width,
		Height:            height,
	}
}

// ApplySnapshot updates the board snapshot while preserving selection stability.
func (u *UIState) ApplySnapshot(snap BoardSnapshot) {
	prevKey := u.Selected
	u.Snapshot = snap
	if len(snap.Sessions) == 0 {
		u.Selected = SessionKey{}
	} else if u.Selected.ID != "" && snapshotContainsSession(snap.Sessions, u.Selected) {
		// Preserve the user's current selection when it is still present,
		// even if the snapshot was collected for an older selection.
	} else if snap.SelectedKey.ID != "" {
		u.Selected = snap.SelectedKey
	} else {
		u.Selected = snap.Sessions[0].Key()
	}
	if u.Selected != prevKey {
		u.PanCol = 0
		u.PanRow = 0
		u.EventsScroll = 0
	}
}

func snapshotContainsSession(sessions []SessionEntry, key SessionKey) bool {
	for _, s := range sessions {
		if s.Namespace == key.Namespace && s.Info.ID == key.ID {
			return true
		}
	}
	return false
}

// SelectedEntry returns the currently selected SessionEntry, if any.
func (u *UIState) SelectedEntry() (SessionEntry, bool) {
	for _, s := range u.Snapshot.Sessions {
		if s.Namespace == u.Selected.Namespace && s.Info.ID == u.Selected.ID {
			return s, true
		}
	}
	if len(u.Snapshot.Sessions) > 0 {
		return u.Snapshot.Sessions[0], true
	}
	return SessionEntry{}, false
}

// SetStatus displays a temporary bottom-bar notification that auto-clears
// after a short TTL (3s for notices, 5s for errors) or on the next keypress.
func (u *UIState) SetStatus(msg string, isErr bool, now time.Time) {
	u.StatusMsg = msg
	u.StatusIsErr = isErr
	if msg == "" {
		u.StatusExpiresAt = time.Time{}
		return
	}
	ttl := statusInfoTTL
	if isErr {
		ttl = statusErrorTTL
	}
	u.StatusExpiresAt = now.Add(ttl)
}

// ClearExpiredStatus clears StatusMsg once its TTL has elapsed and reports
// whether the status bar changed.
func (u *UIState) ClearExpiredStatus(now time.Time) bool {
	if u.StatusMsg == "" || u.StatusExpiresAt.IsZero() {
		return false
	}
	if !now.Before(u.StatusExpiresAt) {
		u.StatusMsg = ""
		u.StatusIsErr = false
		u.StatusExpiresAt = time.Time{}
		return true
	}
	return false
}

// HandleInput updates UIState for a keyboard or SGR mouse event and returns any
// external action (watch, attach, kill, refresh, quit) the runner should perform.
func (u *UIState) HandleInput(ev InputEvent, now time.Time) UIAction {
	// Confirmation modal intercepts all input until resolved.
	if u.KillConfirm != nil {
		switch {
		case ev.Key == KeyRune && (ev.Rune == 'y' || ev.Rune == 'Y'):
			target := *u.KillConfirm
			u.KillConfirm = nil
			return UIAction{Kind: ActionKill, Target: target}
		case ev.Key == KeyEnter:
			target := *u.KillConfirm
			u.KillConfirm = nil
			return UIAction{Kind: ActionKill, Target: target}
		case ev.Key == KeyEsc || ev.Key == KeyCtrlC || (ev.Key == KeyRune && (ev.Rune == 'n' || ev.Rune == 'N' || ev.Rune == 'q')):
			u.KillConfirm = nil
			u.SetStatus("Emergency kill canceled", false, now)
			return UIAction{Kind: ActionNone}
		default:
			return UIAction{Kind: ActionNone}
		}
	}

	// Any new user interaction clears a stale status banner immediately.
	if u.StatusMsg != "" {
		u.SetStatus("", false, now)
	}

	// Help overlay closes on Esc, ?, or q.
	if u.HelpOpen {
		if ev.Key == KeyEsc || ev.Key == KeyCtrlC || (ev.Key == KeyRune && (ev.Rune == '?' || ev.Rune == 'q')) {
			u.HelpOpen = false
		}
		return UIAction{Kind: ActionNone}
	}

	if ev.Mouse != MouseNone {
		return u.handleMouse(ev, now)
	}

	switch ev.Key {
	case KeyCtrlC:
		return UIAction{Kind: ActionQuit}
	case KeyCtrlK:
		if entry, ok := u.SelectedEntry(); ok {
			u.KillConfirm = &KillTarget{
				Namespace: entry.Namespace,
				SessionID: entry.Info.ID,
				Name:      entry.Info.Name,
				Badge:     entry.Badge,
			}
			u.StatusMsg = ""
			u.StatusIsErr = false
		}
		return UIAction{Kind: ActionNone}
	case KeyEnter:
		if entry, ok := u.SelectedEntry(); ok {
			return UIAction{Kind: ActionWatch, Target: targetFromEntry(entry)}
		}
		return UIAction{Kind: ActionNone}
	case KeyTab:
		u.cycleFocus(1)
		return UIAction{Kind: ActionNone}
	case KeyBacktab:
		u.cycleFocus(-1)
		return UIAction{Kind: ActionNone}
	case KeyUp:
		u.moveVertical(-1)
		return UIAction{Kind: ActionRefresh}
	case KeyDown:
		u.moveVertical(1)
		return UIAction{Kind: ActionRefresh}
	case KeyLeft:
		if u.Focus == FocusPreview || u.Zoom {
			u.PanCol = max(0, u.PanCol-4)
		}
		return UIAction{Kind: ActionNone}
	case KeyRight:
		if u.Focus == FocusPreview || u.Zoom {
			u.PanCol += 4
		}
		return UIAction{Kind: ActionNone}
	case KeyPgUp:
		u.moveVertical(-5)
		return UIAction{Kind: ActionRefresh}
	case KeyPgDn:
		u.moveVertical(5)
		return UIAction{Kind: ActionRefresh}
	case KeyEsc:
		if u.Zoom {
			u.Zoom = false
		}
		return UIAction{Kind: ActionNone}
	case KeyRune:
		switch ev.Rune {
		case 'q', 'Q':
			return UIAction{Kind: ActionQuit}
		case '?':
			u.HelpOpen = true
			return UIAction{Kind: ActionNone}
		case 'j':
			u.moveVertical(1)
			return UIAction{Kind: ActionRefresh}
		case 'k':
			u.moveVertical(-1)
			return UIAction{Kind: ActionRefresh}
		case 'h', 'H':
			u.PanCol = max(0, u.PanCol-4)
			return UIAction{Kind: ActionNone}
		case 'l', 'L':
			u.PanCol += 4
			return UIAction{Kind: ActionNone}
		case 'J':
			u.PanRow += 2
			return UIAction{Kind: ActionNone}
		case 'K':
			u.PanRow = max(0, u.PanRow-2)
			return UIAction{Kind: ActionNone}
		case 'w', 'W':
			if entry, ok := u.SelectedEntry(); ok {
				return UIAction{Kind: ActionWatch, Target: targetFromEntry(entry)}
			}
		case 'a', 'A':
			if entry, ok := u.SelectedEntry(); ok {
				return UIAction{Kind: ActionAttach, Target: targetFromEntry(entry)}
			}
		case 'e', 'E':
			u.EventsOpen = !u.EventsOpen
			if !u.EventsOpen && u.Focus == FocusEvents {
				u.Focus = FocusList
			}
			return UIAction{Kind: ActionRefresh}
		case 'z', 'Z':
			u.Zoom = !u.Zoom
			if u.Zoom {
				u.Focus = FocusPreview
			} else {
				u.Focus = FocusList
			}
			return UIAction{Kind: ActionNone}
		case 'r', 'R':
			u.SetStatus("Refreshed", false, now)
			return UIAction{Kind: ActionRefresh}
		}
	}
	return UIAction{Kind: ActionNone}
}

func (u *UIState) handleMouse(ev InputEvent, now time.Time) UIAction {
	m := u.lastLayout
	if m.width == 0 {
		m = u.computeLayout()
	}

	switch ev.Mouse {
	case MousePress:
		if ev.MouseButton != 0 {
			return UIAction{Kind: ActionNone}
		}
		if !u.Zoom && ev.MouseCol < m.sidebarWidth {
			u.Focus = FocusList
			if idx, ok := m.rowToSession[ev.MouseRow]; ok && idx >= 0 && idx < len(u.Snapshot.Sessions) {
				entry := u.Snapshot.Sessions[idx]
				key := entry.Key()
				isDouble := key == u.lastClickKey && now.Sub(u.lastClickTime) <= doubleClickThreshold
				u.lastClickKey = key
				u.lastClickTime = now
				if u.Selected != key {
					u.Selected = key
					u.PanCol = 0
					u.PanRow = 0
					u.EventsScroll = 0
				}
				if isDouble {
					return UIAction{Kind: ActionWatch, Target: targetFromEntry(entry)}
				}
				return UIAction{Kind: ActionRefresh}
			}
			return UIAction{Kind: ActionNone}
		}
		if u.EventsOpen && !u.Zoom && ev.MouseRow >= m.eventsTop {
			u.Focus = FocusEvents
			return UIAction{Kind: ActionNone}
		}
		u.Focus = FocusPreview
		return UIAction{Kind: ActionNone}

	case MouseWheelUp:
		if !u.Zoom && ev.MouseCol < m.sidebarWidth {
			u.selectDelta(-1)
			return UIAction{Kind: ActionRefresh}
		}
		if u.EventsOpen && !u.Zoom && ev.MouseRow >= m.eventsTop {
			u.EventsScroll = max(0, u.EventsScroll-2)
			return UIAction{Kind: ActionNone}
		}
		u.PanRow = max(0, u.PanRow-2)
		return UIAction{Kind: ActionNone}

	case MouseWheelDown:
		if !u.Zoom && ev.MouseCol < m.sidebarWidth {
			u.selectDelta(1)
			return UIAction{Kind: ActionRefresh}
		}
		if u.EventsOpen && !u.Zoom && ev.MouseRow >= m.eventsTop {
			u.EventsScroll += 2
			return UIAction{Kind: ActionNone}
		}
		u.PanRow += 2
		return UIAction{Kind: ActionNone}
	}
	return UIAction{Kind: ActionNone}
}

func (u *UIState) cycleFocus(dir int) {
	if u.Zoom {
		u.Focus = FocusPreview
		return
	}
	order := []PaneFocus{FocusList, FocusPreview}
	if u.EventsOpen {
		order = append(order, FocusEvents)
	}
	idx := 0
	for i, f := range order {
		if f == u.Focus {
			idx = i
			break
		}
	}
	idx = (idx + dir + len(order)) % len(order)
	u.Focus = order[idx]
}

func (u *UIState) moveVertical(delta int) {
	switch {
	case u.Zoom || u.Focus == FocusPreview:
		u.PanRow = max(0, u.PanRow+delta)
	case u.Focus == FocusEvents && u.EventsOpen:
		u.EventsScroll = max(0, u.EventsScroll+delta)
	default:
		u.selectDelta(delta)
	}
}

func (u *UIState) selectDelta(delta int) {
	n := len(u.Snapshot.Sessions)
	if n == 0 {
		return
	}
	cur := 0
	for i, s := range u.Snapshot.Sessions {
		if s.Key() == u.Selected {
			cur = i
			break
		}
	}
	next := cur + delta
	if next < 0 {
		next = 0
	}
	if next >= n {
		next = n - 1
	}
	if next != cur || u.Selected.ID == "" {
		u.Selected = u.Snapshot.Sessions[next].Key()
		u.PanCol = 0
		u.PanRow = 0
		u.EventsScroll = 0
	}
}

func targetFromEntry(entry SessionEntry) KillTarget {
	return KillTarget{
		Namespace: entry.Namespace,
		SessionID: entry.Info.ID,
		Name:      entry.Info.Name,
		Badge:     entry.Badge,
	}
}

func (u *UIState) computeLayout() layoutMetrics {
	w := max(40, u.Width)
	h := max(10, u.Height)
	bodyTop := 1
	bodyHeight := max(1, h-2)

	m := layoutMetrics{
		width:        w,
		height:       h,
		bodyTop:      bodyTop,
		bodyHeight:   bodyHeight,
		rowToSession: make(map[int]int),
	}
	if u.Zoom {
		m.sidebarWidth = 0
		m.detailLeft = 0
		m.detailWidth = w
		m.previewTop = bodyTop + 1
		m.previewRows = max(1, bodyHeight-1)
		return m
	}

	sidebarW := w / 3
	if sidebarW < 28 {
		sidebarW = min(28, w/2)
	}
	if sidebarW > 40 {
		sidebarW = 40
	}
	m.sidebarWidth = sidebarW
	m.detailLeft = sidebarW + 1 // 1-col vertical divider
	m.detailWidth = max(10, w-m.detailLeft)

	headerRows := 2
	eventsRows := 0
	if u.EventsOpen && bodyHeight > 8 {
		eventsRows = min(8, max(5, bodyHeight/4))
	}
	m.eventsRows = eventsRows
	m.previewTop = bodyTop + headerRows
	m.previewRows = max(1, bodyHeight-headerRows-eventsRows)
	if eventsRows > 0 {
		m.eventsTop = m.previewTop + m.previewRows
	}
	return m
}

// Render produces the complete alternate-screen frame for the current UIState.
func (u *UIState) Render() string {
	m := u.computeLayout()
	lines := make([]string, m.height)

	// Row 0: Top header bar.
	lines[0] = u.renderTopBar(m.width)

	if u.HelpOpen {
		u.renderHelpOverlay(lines, m)
	} else if len(u.Snapshot.Sessions) == 0 {
		u.renderEmptyState(lines, m)
	} else if u.Zoom {
		u.renderZoomedPreview(lines, m)
	} else {
		u.renderMasterDetail(lines, m)
	}

	// Bottom status / keybinding / confirmation bar.
	lines[m.height-1] = u.renderBottomBar(m.width)
	u.lastLayout = m

	var sb strings.Builder
	sb.WriteString("\x1b[H")
	for i, line := range lines {
		sb.WriteString(line)
		sb.WriteString("\x1b[0m\x1b[K")
		if i < len(lines)-1 {
			sb.WriteString("\r\n")
		}
	}
	return sb.String()
}

func (u *UIState) renderTopBar(width int) string {
	running, exited := 0, 0
	for _, s := range u.Snapshot.Sessions {
		if s.Info.PaneDead {
			exited++
		} else {
			running++
		}
	}
	scope := "all namespaces"
	if u.ExplicitNamespace != "" {
		scope = "ns: " + u.ExplicitNamespace
	} else if !u.Snapshot.MultiNamespace && len(u.Snapshot.Sessions) > 0 {
		scope = "ns: " + u.Snapshot.Sessions[0].Namespace
	}
	left := fmt.Sprintf(" TAIMUX TOP | %s | %d running", scope, running)
	if exited > 0 {
		left += fmt.Sprintf(" %d exited", exited)
	}
	if len(u.Snapshot.Errors) > 0 {
		left += fmt.Sprintf(" | %d err", len(u.Snapshot.Errors))
	}
	right := "[?] Help  [q] Quit "
	return "\x1b[1;37;44m" + composeLR(left, right, width) + "\x1b[0m"
}

func (u *UIState) renderBottomBar(width int) string {
	if u.KillConfirm != nil {
		shortID := u.KillConfirm.SessionID
		if len(shortID) > 12 {
			shortID = shortID[:12]
		}
		prompt := fmt.Sprintf(" EMERGENCY KILL %s [%s] (id=%s)?  [y/Enter] Confirm  [n/Esc] Cancel", u.KillConfirm.Name, u.KillConfirm.Badge, shortID)
		return "\x1b[1;37;41m" + padRight(truncateWidth(prompt, width), width) + "\x1b[0m"
	}
	if u.StatusMsg != "" {
		style := "\x1b[30;42m"
		if u.StatusIsErr {
			style = "\x1b[1;37;41m"
		}
		return style + padRight(truncateWidth(" "+u.StatusMsg, width), width) + "\x1b[0m"
	}
	keys := " [j/k] Select  [Enter/w] Watch  [a] Attach  [z] Zoom  [e] Events  [Ctrl+K] Kill  [r] Refresh"
	if u.Zoom {
		keys = " ZOOM MODE  [z/Esc] Back  [h/j/k/l] Pan  [Enter/w] Watch  [a] Attach  [Ctrl+K] Kill"
	}
	return "\x1b[30;47m" + padRight(truncateWidth(keys, width), width) + "\x1b[0m"
}

func (u *UIState) renderEmptyState(lines []string, m layoutMetrics) {
	msg1 := "No active taimux sessions found."
	msg2 := "Start one with `taimux start <name>` -- this board refreshes automatically."
	msg3 := ""
	if len(u.Snapshot.Errors) > 0 {
		msg3 = "Errors: " + strings.Join(u.Snapshot.Errors, "; ")
	}
	mid := m.bodyTop + m.bodyHeight/2
	for r := m.bodyTop; r < m.bodyTop+m.bodyHeight; r++ {
		switch r {
		case mid - 1:
			lines[r] = "\x1b[1m" + centerText(msg1, m.width) + "\x1b[0m"
		case mid:
			lines[r] = "\x1b[2m" + centerText(msg2, m.width) + "\x1b[0m"
		case mid + 2:
			if msg3 != "" {
				lines[r] = "\x1b[31m" + centerText(msg3, m.width) + "\x1b[0m"
			} else {
				lines[r] = strings.Repeat(" ", m.width)
			}
		default:
			lines[r] = strings.Repeat(" ", m.width)
		}
	}
}

func (u *UIState) renderHelpOverlay(lines []string, m layoutMetrics) {
	help := []string{
		"TAIMUX TOP -- KEYBOARD & MOUSE CONTROLS",
		"---------------------------------------",
		"j / k / Up / Down    Select session (or scroll focused pane)",
		"Enter / w            Watch session read-only (`taimux attach -w`; C-b d to return)",
		"a                    Attach interactively (`taimux attach`; C-b d to return)",
		"Ctrl+K               Emergency kill (confirmation + immutable ID)",
		"z / Esc              Toggle full-width preview zoom",
		"h / l / J / K        Pan clipped preview viewport",
		"e                    Toggle events / recording drawer",
		"Tab / Shift+Tab      Cycle focused pane (Sessions / Preview / Events)",
		"r                    Force immediate refresh",
		"Mouse click          Select session or focus pane",
		"Mouse double-click   Enter read-only watch mode for session",
		"Mouse wheel          Scroll session list, events, or preview",
		"? / q / Ctrl+C       Close help / Quit",
	}
	startRow := m.bodyTop + max(0, (m.bodyHeight-len(help))/2)
	for r := m.bodyTop; r < m.bodyTop+m.bodyHeight; r++ {
		idx := r - startRow
		if idx >= 0 && idx < len(help) {
			lines[r] = "  " + truncateWidth(help[idx], max(1, m.width-2))
		} else {
			lines[r] = strings.Repeat(" ", m.width)
		}
	}
}

func (u *UIState) renderZoomedPreview(lines []string, m layoutMetrics) {
	entry, ok := u.SelectedEntry()
	if !ok {
		u.renderEmptyState(lines, m)
		return
	}
	previewLines, vp := RenderPreviewLines(u.Snapshot.Preview, m.detailWidth, m.previewRows, u.PanCol, u.PanRow)
	u.PanCol, u.PanRow = vp.PanCol, vp.PanRow

	header := formatPreviewHeader(entry, vp, u.Snapshot.MultiNamespace, m.detailWidth)
	lines[m.bodyTop] = "\x1b[1;36m" + padRight(truncateWidth(header, m.detailWidth), m.detailWidth) + "\x1b[0m"
	for i := 0; i < m.previewRows; i++ {
		row := m.previewTop + i
		if u.Snapshot.PreviewErr != "" && i == 0 {
			lines[row] = "\x1b[31m" + truncateWidth("Preview unavailable: "+u.Snapshot.PreviewErr, m.detailWidth) + "\x1b[0m"
		} else if i < len(previewLines) {
			lines[row] = previewLines[i]
		} else {
			lines[row] = strings.Repeat(" ", m.detailWidth)
		}
	}
}

func (u *UIState) renderMasterDetail(lines []string, m layoutMetrics) {
	sidebar := u.renderSidebarLines(m)
	detail := u.renderDetailLines(m)

	for i := 0; i < m.bodyHeight; i++ {
		r := m.bodyTop + i
		left := ""
		if i < len(sidebar) {
			left = sidebar[i]
		} else {
			left = strings.Repeat(" ", m.sidebarWidth)
		}
		right := ""
		if i < len(detail) {
			right = detail[i]
		} else {
			right = strings.Repeat(" ", m.detailWidth)
		}
		lines[r] = left + "\x1b[0m\x1b[90m|\x1b[0m" + right
	}
}

func (u *UIState) renderSidebarLines(m layoutMetrics) []string {
	out := make([]string, m.bodyHeight)
	title := " SESSIONS"
	if u.Focus == FocusList {
		out[0] = "\x1b[1;36m" + padRight(truncateWidth(title, m.sidebarWidth), m.sidebarWidth) + "\x1b[0m"
	} else {
		out[0] = "\x1b[1m" + padRight(truncateWidth(title, m.sidebarWidth), m.sidebarWidth) + "\x1b[0m"
	}

	type sidebarRow struct {
		isHeader   bool
		headerText string
		sessionIdx int
	}
	var rows []sidebarRow
	lastNS := ""
	for i, s := range u.Snapshot.Sessions {
		if u.Snapshot.MultiNamespace && s.Namespace != lastNS {
			rows = append(rows, sidebarRow{isHeader: true, headerText: fmt.Sprintf(" [%s]", s.Namespace), sessionIdx: -1})
			lastNS = s.Namespace
		}
		rows = append(rows, sidebarRow{sessionIdx: i})
	}

	visible := max(0, m.bodyHeight-1)
	selectedRow := 0
	for i, row := range rows {
		if !row.isHeader && u.Snapshot.Sessions[row.sessionIdx].Key() == u.Selected {
			selectedRow = i
			break
		}
	}
	if selectedRow < u.ListScroll {
		u.ListScroll = selectedRow
	}
	if visible > 0 && selectedRow >= u.ListScroll+visible {
		u.ListScroll = selectedRow - visible + 1
	}
	if u.ListScroll < 0 {
		u.ListScroll = 0
	}

	for lineIdx := 1; lineIdx < m.bodyHeight; lineIdx++ {
		rowIdx := u.ListScroll + (lineIdx - 1)
		screenRow := m.bodyTop + lineIdx
		if rowIdx >= len(rows) {
			out[lineIdx] = strings.Repeat(" ", m.sidebarWidth)
			continue
		}
		row := rows[rowIdx]
		if row.isHeader {
			out[lineIdx] = "\x1b[33m" + padRight(truncateWidth(row.headerText, m.sidebarWidth), m.sidebarWidth) + "\x1b[0m"
			continue
		}
		m.rowToSession[screenRow] = row.sessionIdx
		entry := u.Snapshot.Sessions[row.sessionIdx]
		selected := entry.Key() == u.Selected
		out[lineIdx] = formatSessionRow(entry, selected, m.sidebarWidth)
	}
	return out
}

func (u *UIState) renderDetailLines(m layoutMetrics) []string {
	out := make([]string, m.bodyHeight)
	entry, ok := u.SelectedEntry()
	if !ok {
		for i := range out {
			out[i] = strings.Repeat(" ", m.detailWidth)
		}
		return out
	}

	previewLines, vp := RenderPreviewLines(u.Snapshot.Preview, m.detailWidth, m.previewRows, u.PanCol, u.PanRow)
	u.PanCol, u.PanRow = vp.PanCol, vp.PanRow

	hdr1 := formatPreviewHeader(entry, vp, u.Snapshot.MultiNamespace, m.detailWidth)
	hdr2 := formatSessionSubheader(entry, u.Snapshot.Preview, m.detailWidth)
	if u.Focus == FocusPreview {
		out[0] = "\x1b[1;36m" + padRight(truncateWidth(hdr1, m.detailWidth), m.detailWidth) + "\x1b[0m"
	} else {
		out[0] = "\x1b[1m" + padRight(truncateWidth(hdr1, m.detailWidth), m.detailWidth) + "\x1b[0m"
	}
	if m.bodyHeight > 1 {
		out[1] = "\x1b[2m" + padRight(truncateWidth(hdr2, m.detailWidth), m.detailWidth) + "\x1b[0m"
	}

	for i := 0; i < m.previewRows; i++ {
		idx := 2 + i
		if idx >= m.bodyHeight {
			break
		}
		if u.Snapshot.PreviewErr != "" && i == 0 {
			out[idx] = "\x1b[31m" + padRight(truncateWidth(" Preview unavailable: "+u.Snapshot.PreviewErr, m.detailWidth), m.detailWidth) + "\x1b[0m"
		} else if i < len(previewLines) {
			out[idx] = previewLines[i]
		} else {
			out[idx] = strings.Repeat(" ", m.detailWidth)
		}
	}

	if m.eventsRows > 0 {
		start := 2 + m.previewRows
		feedLabel := " EVENTS [LIFECYCLE]  ([e] hide)"
		if u.Snapshot.EventsFromRecording {
			feedLabel = " EVENTS [REC]  ([e] hide)"
		}
		if u.Focus == FocusEvents {
			out[start] = "\x1b[1;36m" + padRight(truncateWidth(feedLabel, m.detailWidth), m.detailWidth) + "\x1b[0m"
		} else {
			out[start] = "\x1b[1;33m" + padRight(truncateWidth(feedLabel, m.detailWidth), m.detailWidth) + "\x1b[0m"
		}
		avail := m.eventsRows - 1
		if u.Snapshot.EventsErr != "" {
			if start+1 < m.bodyHeight {
				out[start+1] = "\x1b[31m" + padRight(truncateWidth(" "+u.Snapshot.EventsErr, m.detailWidth), m.detailWidth) + "\x1b[0m"
			}
		} else if len(u.Snapshot.Events) == 0 {
			if start+1 < m.bodyHeight {
				out[start+1] = "\x1b[2m" + padRight(truncateWidth(" (no events yet)", m.detailWidth), m.detailWidth) + "\x1b[0m"
			}
		} else {
			// Show newest events at the bottom, scrollable via EventsScroll.
			maxStart := max(0, len(u.Snapshot.Events)-avail)
			if u.EventsScroll > maxStart {
				u.EventsScroll = maxStart
			}
			firstIdx := maxStart - u.EventsScroll
			for i := 0; i < avail; i++ {
				row := start + 1 + i
				if row >= m.bodyHeight {
					break
				}
				evIdx := firstIdx + i
				if evIdx >= 0 && evIdx < len(u.Snapshot.Events) {
					line := formatEventLine(u.Snapshot.Events[evIdx])
					out[row] = padRight(truncateWidth(" "+line, m.detailWidth), m.detailWidth)
				} else {
					out[row] = strings.Repeat(" ", m.detailWidth)
				}
			}
		}
	}
	return out
}

func formatSessionRow(entry SessionEntry, selected bool, width int) string {
	prefix := "  "
	if selected {
		prefix = "> "
	}
	status := "run"
	if entry.Info.PaneDead {
		if entry.Info.ExitCode != nil {
			status = fmt.Sprintf("ex(%d)", *entry.Info.ExitCode)
		} else {
			status = "exit"
		}
	}
	shortBadge := shortBadgeLabel(entry.Badge)
	meta := fmt.Sprintf("[%s] %s w:%d", shortBadge, status, entry.Info.Watchers)
	if entry.Info.RequireWatcher {
		meta += "*"
	}
	if entry.ActiveJob != nil {
		meta += " J"
	}
	if entry.Recording {
		meta += " R"
	}
	nameBudget := max(4, width-len(prefix)-len(meta)-1)
	name := truncateWidth(entry.Info.Name, nameBudget)
	row := fmt.Sprintf("%s%s %s", prefix, padRight(name, nameBudget), meta)
	row = padRight(truncateWidth(row, width), width)
	if selected {
		return "\x1b[7;1m" + row + "\x1b[0m"
	}
	return row
}

func shortBadgeLabel(badge string) string {
	switch badge {
	case "FULL":
		return "FULL"
	case "SANDBOXED":
		return "SBX"
	case "UNRESTRICTED":
		return "UNR"
	default:
		return "LEG"
	}
}

func formatPreviewHeader(entry SessionEntry, vp PreviewViewport, showNS bool, width int) string {
	name := entry.Info.Name
	if showNS {
		name = entry.Namespace + "/" + name
	}
	state := "running"
	if entry.Info.PaneDead {
		if entry.Info.ExitCode != nil {
			state = fmt.Sprintf("exited(%d)", *entry.Info.ExitCode)
		} else {
			state = "exited"
		}
	}
	dims := fmt.Sprintf("%dx%d", entry.Info.Cols, entry.Info.Rows)
	if vp.Clipped {
		dims = fmt.Sprintf("%dx%d of %dx%d (pan %d,%d)", vp.VisibleCols, vp.VisibleRows, vp.Cols, vp.Rows, vp.PanCol, vp.PanRow)
	}
	watch := fmt.Sprintf("w:%d", entry.Info.Watchers)
	if entry.Info.RequireWatcher {
		watch += " (req)"
	}
	return fmt.Sprintf(" %s [%s] %s | %s | %s", name, entry.Badge, state, dims, watch)
}

func formatSessionSubheader(entry SessionEntry, preview *tmux.CaptureResult, width int) string {
	var parts []string
	if entry.ActiveJob != nil {
		parts = append(parts, fmt.Sprintf("job: %s (%s)", entry.ActiveJob.ID, entry.ActiveJob.State))
	}
	if preview != nil && preview.ForegroundCommand != "" {
		parts = append(parts, "fg: "+preview.ForegroundCommand)
	} else if entry.Info.ForegroundCommand != "" {
		parts = append(parts, "fg: "+entry.Info.ForegroundCommand)
	}
	if entry.Recording {
		parts = append(parts, "[REC]")
	}
	if len(parts) == 0 {
		return " [Enter/w] Watch  [a] Attach  [z] Zoom  [e] Events  [Ctrl+K] Kill"
	}
	return " " + strings.Join(parts, " | ")
}

func formatEventLine(ev EventItem) string {
	parts := []string{ev.Timestamp, ev.Type}
	if ev.JobID != "" {
		parts = append(parts, ev.JobID)
	}
	if ev.Summary != "" {
		parts = append(parts, ev.Summary)
	}
	if ev.ExitCode != nil {
		parts = append(parts, fmt.Sprintf("exit=%d", *ev.ExitCode))
	}
	if ev.DurationMs > 0 {
		parts = append(parts, fmt.Sprintf("%dms", ev.DurationMs))
	}
	return strings.Join(parts, "  ")
}

func composeLR(left, right string, width int) string {
	if width <= 0 {
		return ""
	}
	rw := visualWidth(right)
	if rw >= width {
		return truncateWidth(right, width)
	}
	lw := width - rw
	return padRight(truncateWidth(left, lw), lw) + right
}

func centerText(s string, width int) string {
	s = truncateWidth(s, width)
	sw := visualWidth(s)
	if sw >= width {
		return s
	}
	left := (width - sw) / 2
	right := width - sw - left
	return strings.Repeat(" ", left) + s + strings.Repeat(" ", right)
}

func visualWidth(s string) int {
	w := 0
	for len(s) > 0 {
		_, cw, bl := render.NextGrapheme(s)
		if bl <= 0 {
			break
		}
		w += cw
		s = s[bl:]
	}
	return w
}

func truncateWidth(s string, maxCols int) string {
	if maxCols <= 0 {
		return ""
	}
	var sb strings.Builder
	w := 0
	for len(s) > 0 {
		g, cw, bl := render.NextGrapheme(s)
		if bl <= 0 {
			break
		}
		if w+cw > maxCols {
			break
		}
		sb.WriteString(g)
		w += cw
		s = s[bl:]
	}
	return sb.String()
}

func padRight(s string, width int) string {
	sw := visualWidth(s)
	if sw >= width {
		return s
	}
	return s + strings.Repeat(" ", width-sw)
}

// RunOptions configures the interactive `taimux top` TUI loop.
type RunOptions struct {
	Stdin             *os.File
	Stdout            *os.File
	Collector         *Collector
	ExplicitNamespace string
	Interval          time.Duration
	AttachFunc        func(namespace, name string, watch bool) error
	KillFunc          func(ctx context.Context, namespace, name, id string) error
}

// Run starts the interactive raw-TTY monitoring loop and blocks until the user
// quits or ctx is canceled. Terminal state is always restored on return.
func Run(ctx context.Context, opts RunOptions) error {
	if opts.Stdin == nil {
		opts.Stdin = os.Stdin
	}
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.Interval <= 0 {
		opts.Interval = DefaultRefreshInterval
	}
	if opts.Collector == nil {
		opts.Collector = NewCollector(CollectorOptions{ExplicitNamespace: opts.ExplicitNamespace})
	}

	tty, err := NewTTY(opts.Stdin, opts.Stdout)
	if err != nil {
		return err
	}
	if err := tty.Enter(); err != nil {
		return err
	}
	defer func() {
		_ = tty.Restore()
	}()

	cols, rows, _ := tty.Size()
	ui := NewUIState(opts.ExplicitNamespace, cols, rows)

	winchCh := make(chan os.Signal, 2)
	signal.Notify(winchCh, syscall.SIGWINCH)
	defer signal.Stop(winchCh)

	termCh := make(chan os.Signal, 2)
	signal.Notify(termCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(termCh)

	inputCh := make(chan InputEvent, 64)
	stopReader, waitReader := startInputReader(opts.Stdin, inputCh)
	defer func() {
		stopReader()
		waitReader()
	}()

	type pollResult struct {
		gen  uint64
		snap BoardSnapshot
	}
	snapCh := make(chan pollResult, 4)

	// Perform an initial synchronous collection so the first frame has live data.
	ui.ApplySnapshot(opts.Collector.Collect(ctx, ui.Selected, ui.EventsOpen))
	lastFrame := ""
	draw := func() {
		frame := ui.Render()
		if frame != lastFrame {
			_, _ = tty.Write([]byte(frame))
			lastFrame = frame
		}
	}
	draw()

	ticker := time.NewTicker(opts.Interval)
	defer ticker.Stop()

	var pollGen uint64
	polling := false
	pollPending := false
	var pollCancel context.CancelFunc
	defer func() {
		if pollCancel != nil {
			pollCancel()
		}
	}()

	startPoll := func() {
		if polling {
			return
		}
		polling = true
		pollPending = false
		gen := pollGen
		sel := ui.Selected
		incEvents := ui.EventsOpen
		pollCtx, cancel := context.WithCancel(ctx)
		pollCancel = cancel
		go func() {
			defer cancel()
			snap := opts.Collector.Collect(pollCtx, sel, incEvents)
			select {
			case snapCh <- pollResult{gen: gen, snap: snap}:
			case <-ctx.Done():
			}
		}()
	}

	requestFreshPoll := func() {
		pollGen++
		if polling {
			pollPending = true
			if pollCancel != nil {
				pollCancel()
			}
			return
		}
		startPoll()
	}

	invalidateInFlightPoll := func() {
		pollGen++
		pollPending = false
		if pollCancel != nil {
			pollCancel()
		}
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-termCh:
			return nil
		case <-winchCh:
			if c, r, err := tty.Size(); err == nil {
				ui.Width = c
				ui.Height = r
				lastFrame = ""
				draw()
			}
		case <-ticker.C:
			if ui.ClearExpiredStatus(time.Now()) {
				draw()
			}
			startPoll()
		case res := <-snapCh:
			polling = false
			pollCancel = nil
			if res.gen == pollGen {
				ui.ClearExpiredStatus(time.Now())
				ui.ApplySnapshot(res.snap)
				draw()
			}
			if pollPending {
				startPoll()
			}
		case ev := <-inputCh:
			action := ui.HandleInput(ev, time.Now())
			switch action.Kind {
			case ActionQuit:
				return nil
			case ActionRefresh:
				draw()
				requestFreshPoll()
			case ActionWatch, ActionAttach:
				watch := action.Kind == ActionWatch
				if opts.AttachFunc != nil {
					invalidateInFlightPoll()
					// Cleanly suspend stdin polling and restore terminal before handing off to tmux attach.
					stopReader()
					waitReader()
					_ = tty.Restore()
					attachErr := opts.AttachFunc(action.Target.Namespace, action.Target.Name, watch)
					if err := tty.Enter(); err != nil {
						return err
					}
					if c, r, err := tty.Size(); err == nil {
						ui.Width = c
						ui.Height = r
					}
					stopReader, waitReader = startInputReader(opts.Stdin, inputCh)
					if attachErr != nil {
						ui.SetStatus(fmt.Sprintf("Attach failed: %v", attachErr), true, time.Now())
					} else {
						ui.SetStatus(fmt.Sprintf("Returned from %s", action.Target.Name), false, time.Now())
					}
					lastFrame = ""
					ui.ApplySnapshot(opts.Collector.Collect(ctx, ui.Selected, ui.EventsOpen))
					draw()
				}
			case ActionKill:
				if opts.KillFunc != nil {
					invalidateInFlightPoll()
					killCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
					killErr := opts.KillFunc(killCtx, action.Target.Namespace, action.Target.Name, action.Target.SessionID)
					cancel()
					if killErr != nil {
						ui.SetStatus(fmt.Sprintf("Kill failed: %v", killErr), true, time.Now())
					} else {
						ui.SetStatus(fmt.Sprintf("Terminated %s (%s)", action.Target.Name, action.Target.Badge), false, time.Now())
					}
					ui.ApplySnapshot(opts.Collector.Collect(ctx, ui.Selected, ui.EventsOpen))
					draw()
				}
			default:
				draw()
			}
		}
	}
}

// startInputReader polls stdin using unix.Poll with a 50ms timeout so it can be
// cleanly stopped before handing the TTY over to `tmux attach`.
func startInputReader(in *os.File, out chan<- InputEvent) (stop func(), wait func()) {
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		fd := int32(in.Fd())
		var pending []byte
		buf := make([]byte, 256)
		for {
			select {
			case <-stopCh:
				return
			default:
			}
			fds := []unix.PollFd{{Fd: fd, Events: unix.POLLIN}}
			n, err := unix.Poll(fds, 50)
			if err != nil {
				if err == unix.EINTR {
					continue
				}
				return
			}
			if n == 0 || fds[0].Revents&unix.POLLIN == 0 {
				continue
			}
			nr, err := in.Read(buf)
			if nr > 0 {
				pending = append(pending, buf[:nr]...)
				events, consumed := ParseInput(pending)
				if consumed > 0 {
					pending = append(pending[:0], pending[consumed:]...)
				}
				for _, ev := range events {
					select {
					case out <- ev:
					case <-stopCh:
						return
					}
				}
			}
			if err != nil {
				return
			}
		}
	}()
	var stopped bool
	return func() {
			if !stopped {
				stopped = true
				close(stopCh)
			}
		}, func() {
			<-doneCh
		}
}
