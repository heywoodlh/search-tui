package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// TestBangMenuOpens checks the dropdown lists the engines a fragment matches
// and that it stays a compact menu, not a full-screen list.
func TestBangMenuOpens(t *testing.T) {
	m := testModel(t)
	send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	send(m, kp("i"))
	for _, r := range "!g" {
		send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if !m.bangMenu.open {
		t.Fatalf("bang menu should open: input=%q items=%d", m.input.Value(), len(m.bangMenu.items))
	}
	names := map[string]bool{}
	for _, it := range m.bangMenu.items {
		names[it.bang] = true
	}
	// Prefix matches come first and contains-matches are kept too.
	for _, want := range []string{"!g", "!gh", "!github", "!gitlab"} {
		if !names[want] {
			t.Errorf("%s missing from %v", want, names)
		}
	}
	if m.bangMenu.items[0].bang != "!g" {
		t.Errorf("first item = %q, want the exact match", m.bangMenu.items[0].bang)
	}
	_, _, count := m.bangMenuGeometry()
	if count > 10 {
		t.Errorf("dropdown shows %d rows, want at most 10", count)
	}
	view := stripANSI(m.View())
	if !strings.Contains(view, "!gh") || !strings.Contains(view, "github") {
		t.Errorf("dropdown is not drawn:\n%s", view)
	}
	if strings.Count(view, "!ghc") > 1 {
		t.Errorf("the menu should not be drawn twice:\n%s", view)
	}
}
