package tui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/heywoodlh/search-tui/internal/app"
	"github.com/heywoodlh/search-tui/internal/engine"
)

// TestShiftTabIsTheNixSelector checks that one key moves through the channels
// of a package search and the configuration sources of an option search, and
// that the old bracket keys are gone.
func TestShiftTabIsTheNixSelector(t *testing.T) {
	m := testModel(t)
	send(m, tea.WindowSizeMsg{Width: 120, Height: 40})

	// Packages: shift+tab is the next channel.
	m.opts.Kind, m.plan.Query.Kind, m.plan.Query.Text = engine.KindPackages, engine.KindPackages, "ripgrep"
	m.opts.Channel = ""
	send(m, kp("shift+tab"))
	if m.opts.Channel != engine.NixChannels[1] {
		t.Errorf("channel = %q, want %q", m.opts.Channel, engine.NixChannels[1])
	}
	send(m, kp("shift+tab"))
	if m.opts.Channel != engine.NixChannels[2] {
		t.Errorf("channel = %q, want %q", m.opts.Channel, engine.NixChannels[2])
	}
	// It wraps, so there is no separate "back" key.
	send(m, kp("shift+tab"))
	if m.opts.Channel != engine.NixChannels[0] {
		t.Errorf("channel should wrap to %q, got %q", engine.NixChannels[0], m.opts.Channel)
	}

	// Options: shift+tab is the next configuration source.
	m.opts.Kind, m.plan.Query.Kind = engine.KindOptions, engine.KindOptions
	m.opts.Source = ""
	send(m, kp("shift+tab"))
	if m.opts.Source != engine.NixSources[1] {
		t.Errorf("source = %q, want %q", m.opts.Source, engine.NixSources[1])
	}

	// The bracket keys no longer do anything.
	m.plan.Query.Kind = engine.KindPackages
	before := m.opts.Channel
	for _, k := range []string{"]", "[", "}", "{"} {
		send(m, kp(k))
	}
	if m.opts.Channel != before {
		t.Errorf("bracket keys changed the channel: %q -> %q", before, m.opts.Channel)
	}
}

// TestNixHintInTheBottomLine checks the selector is advertised only where it
// works, and that the noisy hints are gone.
func TestNixHintInTheBottomLine(t *testing.T) {
	m := testModel(t)
	send(m, tea.WindowSizeMsg{Width: 200, Height: 40})

	m.plan.Query.Kind = engine.KindPackages
	line := stripANSI(m.renderHints(m.statusHints(), 200))
	if !strings.Contains(line, "shift+tab") {
		t.Errorf("package search should hint shift+tab: %q", line)
	}
	m.plan.Query.Kind = engine.KindOptions
	if line := stripANSI(m.renderHints(m.statusHints(), 200)); !strings.Contains(line, "shift+tab") {
		t.Errorf("option search should hint shift+tab: %q", line)
	}
	m.plan.Query.Kind = engine.KindWeb
	line = stripANSI(m.renderHints(m.statusHints(), 200))
	if strings.Contains(line, "shift+tab") {
		t.Errorf("a web search should not hint the nix selector: %q", line)
	}
	// Y, enter and tab remain shortcuts but are documented in the help.
	for _, gone := range []string{" copy code", " details", " engines"} {
		if strings.Contains(line, gone) {
			t.Errorf("hint %q should not be in the bottom line: %q", gone, line)
		}
	}
}

// TestImageResultsShowPreviews checks that a page of image results renders a
// thumbnail per item, and that the selected one expands its facts.
func TestImageResultsShowPreviews(t *testing.T) {
	m := testModel(t)
	send(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := 0; i < 8; i++ {
		img.Set(i, i, color.RGBA{R: 200, B: 40, A: 255})
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	m.plan.Query.Kind = engine.KindImages
	m.setResults([]engine.Result{
		{Title: "Red panda", URL: "https://img.example/a.jpg", Engine: "bing", Meta: "1600×1067 · jpeg · a.example",
			Image:   &engine.Image{Full: "https://img.example/a.jpg", Thumb: "https://img.example/a_t.jpg", Format: "jpeg", Source: "https://a.example/page"},
			Details: []engine.Detail{{Label: "image", Value: "https://img.example/a.jpg"}}},
		{Title: "Panda cub", URL: "https://img.example/b.jpg", Engine: "bing", Meta: "800×600 · png · b.example",
			Image: &engine.Image{Full: "https://img.example/b.jpg", Thumb: "https://img.example/b_t.jpg", Format: "png", Source: "https://b.example/page"}},
	})
	m.thumbs["https://img.example/a_t.jpg"] = buf.Bytes()
	m.thumbs["https://img.example/b_t.jpg"] = buf.Bytes()

	view := stripANSI(m.View())
	if strings.Count(view, "▀") < 10 {
		t.Errorf("both results should show a thumbnail:\n%s", view)
	}
	if !strings.Contains(view, "1600×1067") || !strings.Contains(view, "800×600") {
		t.Errorf("image facts missing:\n%s", view)
	}
	if !strings.Contains(view, "[1]") || !strings.Contains(view, "[2]") {
		t.Errorf("image results should keep their link numbers:\n%s", view)
	}
	// The peek strip is dropped for images (the items carry it), and enter
	// opens the full view with the picture and its facts.
	send(m, kp("enter"))
	detail := stripANSI(m.View())
	if m.mode != modeDetail {
		t.Fatalf("enter should open the details, mode = %v", m.mode)
	}
	if !strings.Contains(detail, "image: https://img.example/a.jpg") {
		t.Errorf("the details should list the image URL:\n%s", detail)
	}
	if lines := strings.Split(view, "\n"); len(lines) > 40 {
		t.Errorf("frame grew to %d lines", len(lines))
	}
}

// TestChallengeIsOffered checks a bot challenge is surfaced with its URL and
// that O opens it.
func TestChallengeIsOffered(t *testing.T) {
	m := testModel(t)
	send(m, tea.WindowSizeMsg{Width: 120, Height: 40})
	m.searchID = 1
	send(m, resultsMsg{
		pid: m.pid, id: 1, text: "q",
		plan:    mustPlan(t, m, "q"),
		results: []engine.Result{{Title: "A", URL: "https://a"}},
	})
	if m.challenge != "" {
		t.Fatal("a plain result should not set a challenge")
	}
	plan := mustPlan(t, m, "q")
	plan.Challenge = "https://kagi.com/turnstile?r=/html/search"
	send(m, resultsMsg{pid: m.pid, id: 1, text: "q", plan: plan, results: []engine.Result{{Title: "A", URL: "https://a"}}})
	if m.challenge != plan.Challenge {
		t.Fatalf("challenge = %q", m.challenge)
	}
	line := stripANSI(m.View())
	if !strings.Contains(line, "bot challenge") || !strings.Contains(line, "kagi.com/turnstile") {
		t.Errorf("the challenge URL should be visible:\n%s", line)
	}
	// O opens it; the browser command fails in a test, but the challenge is
	// consumed and the error says what happened rather than staying silent.
	send(m, kp("O"))
	if m.challenge != "" {
		t.Error("O should consume the challenge")
	}
}

// mustPlan builds a plan for q with the model's app.
func mustPlan(t *testing.T, m *Model, q string) app.Plan {
	t.Helper()
	p, err := m.app.Plan(q, m.opts)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
