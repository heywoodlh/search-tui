package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Floating windows. The help is a box centred over the frame, like Helix's
// space menu: the results stay visible around it, and it scrolls on its own.

// helpBox is the size of the floating help window.
func (m *Model) helpBox() (w, h int) {
	w = min(max(m.width-10, 20), 96)
	h = min(max(m.height-6, 8), 30)
	if m.width < 24 {
		w = m.width
	}
	if m.height < 10 {
		h = m.height
	}
	return w, h
}

// overlayHelp draws the help over the frame, centred, with a titled border.
func (m *Model) overlayHelp(frame []string) []string {
	if m.width < 8 || m.height < 5 {
		return frame // no room for a window: the frame alone has to do
	}
	w, h := m.helpBox()
	innerW, innerH := max(w-2, 1), max(h-2, 1)
	m.help.Width, m.help.Height = innerW, max(innerH-1, 1)
	rows := []string{m.st.muted.Render(ansi.Truncate("? or esc closes · j/k scrolls", innerW, "…"))}
	for _, line := range strings.Split(m.help.View(), "\n") {
		if len(rows) >= innerH {
			break
		}
		rows = append(rows, ansi.Truncate(line, innerW, ""))
	}
	for len(rows) < innerH {
		rows = append(rows, "")
	}
	// Pad every row to the same width so the border closes on the right; a
	// style Width() would fight the border's own columns.
	for i, r := range rows {
		if pad := innerW - lipgloss.Width(r); pad > 0 {
			rows[i] = r + strings.Repeat(" ", pad)
		}
	}
	border := lipgloss.RoundedBorder()
	if m.app.Cfg.UI.ASCII {
		border = lipgloss.NormalBorder()
	}
	box := lipgloss.NewStyle().
		Border(border).
		BorderForeground(m.st.accentColor).
		Render(strings.Join(rows, "\n"))
	x := max((m.width-w)/2, 0)
	y := max((m.height-h)/2, 0)
	return overlayLines(frame, strings.Split(box, "\n"), x, y)
}

// overlayLines splices box over frame at (x, y), keeping the frame visible
// around it. Rows are truncated on column boundaries, so wide characters and
// colour codes survive.
func overlayLines(frame, box []string, x, y int) []string {
	for len(frame) < y+len(box) {
		frame = append(frame, "")
	}
	for i, bl := range box {
		row := y + i
		if row < 0 || row >= len(frame) {
			continue
		}
		left := ansi.Truncate(frame[row], x, "")
		if pad := x - lipgloss.Width(left); pad > 0 {
			left += strings.Repeat(" ", pad)
		}
		right := ansi.TruncateLeft(frame[row], x+lipgloss.Width(bl), "")
		frame[row] = left + bl + right
	}
	return frame
}
