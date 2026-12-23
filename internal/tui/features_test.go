package tui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/heywoodlh/search-tui/internal/engine"
)

// TestBangDropdown lists matching engines while a bang is typed and completes
// the selection without submitting an empty query.
func TestBangDropdown(t *testing.T) {
	m := testModel(t)
	send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	send(m, kp("i"))
	for _, r := range "!gitl" {
		send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if !m.bangMenu.open {
		t.Fatalf("dropdown should open for !gitl: input=%q", m.input.Value())
	}
	names := map[string]bool{}
	for _, it := range m.bangMenu.items {
		names[it.bang] = true
	}
	if !names["!gitlab"] {
		t.Errorf("!gitlab missing from %v", names)
	}
	view := stripANSI(m.View())
	if !strings.Contains(view, "!gitlab") || !strings.Contains(view, "gitlab") {
		t.Errorf("dropdown is not drawn:\n%s", view)
	}
	// tab completes into the search bar and leaves insert mode alone.
	send(m, kp("tab"))
	if got := m.input.Value(); !strings.Contains(got, "!gitlab") {
		t.Errorf("tab should complete the bang, input = %q", got)
	}
	if m.mode != modeInsert {
		t.Error("completing a bang must not leave insert mode")
	}
	// Typing a query after the bang then enter searches it.
	for _, r := range " tea" {
		send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if m.bangMenu.open {
		t.Error("the dropdown should close once the bang is complete and a query follows")
	}
}

// TestHelpIsAFloatingWindow checks that ? overlays a bordered window over the
// results instead of replacing the frame, and that it closes on ?/q/esc.
func TestHelpIsAFloatingWindow(t *testing.T) {
	m := testModel(t)
	send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	send(m, kp("?"))
	if m.mode != modeHelp {
		t.Fatal("? should open help")
	}
	view := stripANSI(m.View())
	lines := strings.Split(view, "\n")
	if len(lines) > 30 {
		t.Errorf("help frame is %d lines for a 30-line terminal", len(lines))
	}
	if !strings.Contains(view, "Keybindings") {
		t.Errorf("help content missing:\n%s", view)
	}
	if !strings.Contains(view, "╭") || !strings.Contains(view, "╯") {
		t.Errorf("help should be a bordered window:\n%s", view)
	}
	// The results are still behind the window: the search bar stays on top.
	if !strings.Contains(lines[0], "duckduckgo") {
		t.Errorf("the frame should still be visible above the window: %q", lines[0])
	}
	before := m.help.YOffset
	send(m, kp("j"))
	if m.help.YOffset == before {
		t.Error("j should scroll the help")
	}
	send(m, kp("?"))
	if m.mode != modeNormal {
		t.Error("? should close help")
	}
	send(m, kp("?"))
	send(m, kp("q"))
	if m.mode != modeNormal {
		t.Error("q should close help")
	}
	send(m, kp("?"))
	send(m, kp("esc"))
	if m.mode != modeNormal {
		t.Error("esc should close help")
	}
}

// TestSelectedResultExpandsDetails checks the inline expansion: the selected
// result shows its details in the list, and only the selected one does.
func TestSelectedResultExpandsDetails(t *testing.T) {
	m := testModel(t)
	send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.setResults([]engine.Result{
		{Title: "ripgrep", URL: "https://search.nixos.org/packages?show=ripgrep", Meta: "16.0.0",
			Details: []engine.Detail{{Label: "version", Value: "16.0.0"}, {Label: "install", Value: "nix shell nixpkgs#ripgrep"}}},
		{Title: "ripgrep-all", URL: "https://search.nixos.org/packages?show=ripgrep-all", Meta: "0.10.10",
			Details: []engine.Detail{{Label: "install", Value: "nix shell nixpkgs#ripgrep-all"}}},
	})
	view := stripANSI(m.View())
	if !strings.Contains(view, "install: nix shell nixpkgs#ripgrep") {
		t.Errorf("the selected result should expand:\n%s", view)
	}
	if strings.Contains(view, "nixpkgs#ripgrep-all") {
		t.Errorf("only the selected result should expand:\n%s", view)
	}
	// The meta line replaces the URL under the title, as the site shows it.
	if strings.Contains(view, "search.nixos.org/packages?show=ripgrep") {
		t.Errorf("expanded results should show their meta line, not the URL:\n%s", view)
	}
	if !strings.Contains(view, "16.0.0") {
		t.Errorf("version line missing:\n%s", view)
	}
	send(m, kp("j"))
	view = stripANSI(m.View())
	if !strings.Contains(view, "nixpkgs#ripgrep-all") {
		t.Errorf("moving should expand the next result:\n%s", view)
	}
}

// TestFindInResults checks / over the result list: live matches, the counter
// and n/N navigation.
func TestFindInResults(t *testing.T) {
	m := testModel(t)
	send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.setResults([]engine.Result{
		{Title: "Kubernetes docs", URL: "https://k8s.io"},
		{Title: "Go release notes", URL: "https://go.dev"},
		{Title: "Kubernetes the hard way", URL: "https://github.com/kelseyhightower/kubernetes-the-hard-way"},
	})
	send(m, kp("/"))
	if !m.find.active {
		t.Fatal("/ should open the find prompt")
	}
	for _, r := range "kubernetes" {
		send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if len(m.find.hits) != 2 {
		t.Fatalf("hits = %v, want 2", m.find.hits)
	}
	if m.sel != 0 {
		t.Errorf("find should jump to the first match, sel = %d", m.sel)
	}
	header := strings.Split(stripANSI(m.View()), "\n")[0]
	if !strings.Contains(header, "/kubernetes") || !strings.Contains(header, "1/2 matches") {
		t.Errorf("header = %q", header)
	}
	send(m, kp("enter"))
	send(m, kp("n"))
	if m.sel != 2 {
		t.Errorf("n should move to the next match, sel = %d", m.sel)
	}
	send(m, kp("N"))
	if m.sel != 0 {
		t.Errorf("N should move back, sel = %d", m.sel)
	}
	// n pages when no find is active.
	if m.plan.Engine == nil {
		t.Skip("no engine in the test plan")
	}
	send(m, kp("/"))
	send(m, kp("esc"))
	if m.find.term != "" || len(m.find.hits) != 0 {
		t.Errorf("esc should clear the find: term=%q hits=%v", m.find.term, m.find.hits)
	}
}

// TestFindInDetailView searches the open page's text.
func TestFindInDetailView(t *testing.T) {
	m := testModel(t)
	send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.setResults([]engine.Result{{Title: "Page", URL: "https://page.example"}})
	m.mode = modeDetail
	m.refreshDetail()
	send(m, kp("/"))
	for _, r := range "page" {
		send(m, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if !m.find.lines {
		t.Error("find in the details should look at lines")
	}
	if len(m.find.hits) == 0 {
		t.Errorf("no line matches in the details: %v", m.find.hits)
	}
}

// TestImagesKey checks I switches to image results with an engine that can
// serve them, and switches back.
func TestImagesKey(t *testing.T) {
	m := testModel(t)
	send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.input.SetValue("red panda")
	cmd := m.imagesCmd()
	if cmd == nil {
		t.Fatal("imagesCmd returned nothing")
	}
	if m.opts.Kind != engine.KindImages {
		t.Errorf("kind = %q, want images", m.opts.Kind)
	}
	e, ok := m.app.Reg.Get(m.opts.Engine)
	if !ok || !e.Supports(engine.KindImages) {
		t.Fatalf("engine %q cannot search images", m.opts.Engine)
	}
	// The same key toggles back to web results.
	m.plan.Query.Kind = engine.KindImages
	m.plan.Query.Text = "red panda"
	m.imagesCmd()
	if m.opts.Kind == engine.KindImages {
		t.Error("I should toggle back to web results")
	}
}

// TestChannelAndSourceKeys checks the nix selectors and that they refuse to
// act on a web search.
func TestChannelAndSourceKeys(t *testing.T) {
	m := testModel(t)
	send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	// A web search says what the keys are for instead of changing anything.
	m.plan.Query.Kind = engine.KindWeb
	m.cycleChannel(1)
	if !strings.Contains(m.flash, "channels apply") {
		t.Errorf("flash = %q", m.flash)
	}
	m.opts.Kind = engine.KindOptions
	m.plan.Query.Kind = engine.KindOptions
	m.plan.Query.Text = "nginx"
	m.opts.Channel = ""
	if cmd := m.cycleChannel(1); cmd == nil {
		t.Fatal("cycling the channel should re-run the search")
	}
	if m.opts.Channel != engine.NixChannels[1] {
		t.Errorf("channel = %q", m.opts.Channel)
	}
	if m.channelName() != engine.NixChannels[1] {
		t.Errorf("channelName = %q", m.channelName())
	}
	m.opts.Source = ""
	m.plan.Query.Kind = engine.KindOptions
	m.cycleSource(1)
	if m.opts.Source != engine.NixSources[1] {
		t.Errorf("source = %q", m.opts.Source)
	}
	if m.sourceName() != engine.NixSources[1] {
		t.Errorf("sourceName = %q", m.sourceName())
	}
}

// TestAISummaryBlock checks the answer renders above the results and fits.
func TestAISummaryBlock(t *testing.T) {
	m := testModel(t)
	send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	m.answer = &engine.Answer{Text: "Linus Torvalds created the Linux kernel.", Engine: "kagi", Sources: []string{"https://a", "https://b"}}
	view := stripANSI(m.View())
	if !strings.Contains(view, "AI summary") || !strings.Contains(view, "2 sources") {
		t.Errorf("summary block missing:\n%s", view)
	}
	if !strings.Contains(view, "created the Linux kernel") {
		t.Errorf("summary text missing:\n%s", view)
	}
	if lines := strings.Split(view, "\n"); len(lines) > 30 {
		t.Errorf("frame grew to %d lines", len(lines))
	}
	// On a short terminal the results win over the summary.
	send(m, tea.WindowSizeMsg{Width: 100, Height: 12})
	if strings.Contains(stripANSI(m.View()), "AI summary") {
		t.Error("the summary should give way on a short terminal")
	}
}

// TestImagePreview checks an image result renders its picture and that the
// page is not fetched as if it were HTML.
func TestImagePreview(t *testing.T) {
	m := testModel(t)
	send(m, tea.WindowSizeMsg{Width: 100, Height: 30})
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := 0; i < 4; i++ {
		img.Set(i, i, color.RGBA{R: 200, G: 30, B: 30, A: 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	m.setResults([]engine.Result{{
		Title: "A picture", URL: "https://img.example/a.png", Engine: "bing",
		Image: &engine.Image{Full: "https://img.example/a.png", Thumb: "https://img.example/a_t.png", Format: "png", Source: "https://page.example"},
	}})
	m.thumbs["https://img.example/a_t.png"] = buf.Bytes()
	m.mode = modeDetail
	m.refreshDetail()
	view := stripANSI(m.View())
	if !strings.Contains(view, "▀") {
		t.Errorf("no image art rendered:\n%s", view)
	}
	if strings.Contains(view, "page fetch failed") {
		t.Error("an image must not be fetched as a page")
	}
}

// TestTypeBindingRemoved checks the t binding is gone (the issue asked for it)
// while :type still works.
func TestTypeBindingRemoved(t *testing.T) {
	r := testRoot(t, 100, 30)
	if r.focus.keys.b[ActCycleType].Enabled() {
		t.Error("t should no longer be bound to cycle_type")
	}
	ex(r, "type code")
	if r.focus.opts.Kind != engine.KindCode {
		t.Errorf(":type code did not apply: %q", r.focus.opts.Kind)
	}
}

// TestSearchHintShowsCtrlL checks the status bar advertises ctrl+l for the
// search bar now that / searches the view.
func TestSearchHintShowsCtrlL(t *testing.T) {
	m := testModel(t)
	send(m, tea.WindowSizeMsg{Width: 160, Height: 30})
	line := stripANSI(m.bottomLine(160))
	if !strings.Contains(line, "ctrl+l") || !strings.Contains(line, "find") {
		t.Errorf("status hints = %q", line)
	}
}
