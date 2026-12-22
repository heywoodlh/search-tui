package tui

import (
	"fmt"
	"net/url"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// The bang menu is the dropdown shown while a !bang is being typed in the
// search bar: it lists the engines that match what has been typed so far, so
// `!g` shows github and gitlab without remembering the names.

type bangItem struct {
	bang   string // with the leading !
	target string // engine name, engine:kind or a URL
}

type bangMenu struct {
	open  bool
	items []bangItem
	idx   int
	// word is the fragment being completed, including the leading !.
	word string
}

// bangTarget renders a bang's destination for the dropdown.
func bangTarget(t string) string {
	if strings.Contains(t, "://") || strings.Contains(t, "{query") {
		if u, err := url.Parse(strings.ReplaceAll(t, "{query}", "q")); err == nil && u.Host != "" {
			return strings.TrimPrefix(u.Host, "www.")
		}
		return "browser"
	}
	if name, kind, ok := strings.Cut(t, ":"); ok && kind != "" {
		return name + " " + kind
	}
	return t
}

// refreshBangMenu recomputes the dropdown from the search bar's contents.
func (m *Model) refreshBangMenu() {
	v := m.input.Value()
	i := strings.LastIndexByte(v, ' ') + 1
	word := v[i:]
	if !strings.HasPrefix(word, "!") || m.mode != modeInsert {
		m.bangMenu = bangMenu{}
		return
	}
	frag := strings.ToLower(word[1:])
	var prefix, contains []bangItem
	seen := map[string]bool{}
	for _, e := range m.app.Bangs.List() {
		name := strings.TrimPrefix(e.Bang, "!")
		if frag != "" && !strings.Contains(strings.ToLower(name), frag) {
			continue
		}
		if seen[e.Bang] {
			continue
		}
		seen[e.Bang] = true
		it := bangItem{bang: e.Bang, target: bangTarget(e.Target)}
		if strings.HasPrefix(strings.ToLower(name), frag) {
			prefix = append(prefix, it)
		} else {
			contains = append(contains, it)
		}
	}
	sort.SliceStable(prefix, func(i, j int) bool { return len(prefix[i].bang) < len(prefix[j].bang) })
	items := make([]bangItem, 0, len(prefix)+len(contains))
	items = append(items, prefix...)
	items = append(items, contains...)
	const maxItems = 40
	if len(items) > maxItems {
		items = items[:maxItems]
	}
	idx := m.bangMenu.idx
	if idx >= len(items) {
		idx = 0
	}
	m.bangMenu = bangMenu{open: len(items) > 0, items: items, idx: idx, word: word}
}

// bangMenuKey handles keys while the dropdown is open. It reports whether the
// key belonged to the menu.
func (m *Model) bangMenuKey(msg tea.KeyMsg) (bool, tea.Cmd) {
	switch msg.String() {
	case "down", "ctrl+n":
		m.bangMove(1)
		return true, nil
	case "up", "ctrl+p":
		m.bangMove(-1)
		return true, nil
	case "tab":
		return true, m.acceptBang(false)
	case "enter":
		return true, m.acceptBang(true)
	case "esc":
		m.bangMenu = bangMenu{}
		return true, nil
	}
	// Any other key keeps editing; the menu follows what is typed.
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.refreshBangMenu()
	return true, cmd
}

func (m *Model) bangMove(d int) {
	n := len(m.bangMenu.items)
	if n == 0 {
		return
	}
	m.bangMenu.idx = ((m.bangMenu.idx+d)%n + n) % n
}

// acceptBang completes the selected bang. submit runs the search when the
// bang is followed by a query.
func (m *Model) acceptBang(submit bool) tea.Cmd {
	if !m.bangMenu.open || len(m.bangMenu.items) == 0 {
		return nil
	}
	b := m.bangMenu.items[m.bangMenu.idx].bang
	v := m.input.Value()
	i := strings.LastIndexByte(v, ' ') + 1
	rest := strings.TrimSpace(v[:i])
	m.input.SetValue(strings.TrimSpace(rest + " " + b + " "))
	m.input.CursorEnd()
	m.bangMenu = bangMenu{}
	if !submit {
		return nil
	}
	if strings.TrimSpace(rest) == "" {
		return nil // only a bang: let the query be typed next
	}
	return m.submit()
}

// bangMenuGeometry returns the dropdown's top row and the visible window.
func (m *Model) bangMenuGeometry() (top, start, count int) {
	l := m.layout()
	top = max(l.inputH, 1)
	avail := m.height - top - l.statusH - 2 // borders
	// A dropdown, not a full-screen list: ten rows scroll under the cursor.
	const maxRows = 10
	count = max(min(len(m.bangMenu.items), min(avail, maxRows)), 1)
	start = 0
	if m.bangMenu.idx >= count {
		start = m.bangMenu.idx - count + 1
	}
	return top, start, count
}

func (m *Model) bangMenuLines() []string {
	_, start, count := m.bangMenuGeometry()
	nameW, targetW := 0, 0
	for _, it := range m.bangMenu.items {
		nameW = max(nameW, lipgloss.Width(it.bang))
		targetW = max(targetW, lipgloss.Width(it.target))
	}
	maxW := max(min(nameW+targetW+6, m.width-2), 12)
	var rows []string
	for i := start; i < min(start+count, len(m.bangMenu.items)); i++ {
		it := m.bangMenu.items[i]
		name := fmt.Sprintf("%-*s", nameW, it.bang)
		target := ansi.Truncate(it.target, max(maxW-nameW-4, 3), "…")
		if i == m.bangMenu.idx {
			row := m.st.selTitle.Render(name) + " " + m.st.accent.Render(target)
			row += strings.Repeat(" ", max(maxW-2-lipgloss.Width(row), 0))
			rows = append(rows, m.st.bar.Render(m.st.pointer)+row+" ")
			continue
		}
		row := m.st.title.Render(name) + " " + m.st.muted.Render(target)
		rows = append(rows, " "+row)
	}
	border := lipgloss.RoundedBorder()
	if m.app.Cfg.UI.ASCII {
		border = lipgloss.NormalBorder()
	}
	box := lipgloss.NewStyle().Border(border).BorderForeground(m.st.accentColor).Render(strings.Join(rows, "\n"))
	return strings.Split(box, "\n")
}

// overlayBangMenu draws the dropdown over the frame lines, under the search
// bar, the way the engine picker does.
func (m *Model) overlayBangMenu(lines []string) []string {
	if !m.bangMenu.open || m.height < 4 {
		return lines
	}
	top, _, _ := m.bangMenuGeometry()
	for i, bl := range m.bangMenuLines() {
		row := top + i
		if row >= len(lines) {
			break
		}
		bw := lipgloss.Width(bl)
		if bw >= m.width {
			lines[row] = ansi.Truncate(bl, m.width, "")
			continue
		}
		lines[row] = bl + ansi.TruncateLeft(lines[row], bw, "")
	}
	return lines
}
