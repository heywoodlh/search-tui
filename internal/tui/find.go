package tui

import (
	"context"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/heywoodlh/search-tui/internal/app"
	"github.com/heywoodlh/search-tui/internal/engine"
)

// The "/" search looks through what is already on screen — the result list,
// or the page open in the details — instead of starting a new web search.
// Matches are highlighted, n and N move between them, and esc clears them.

// startFind opens the find prompt, or closes and clears an existing search.
func (m *Model) startFind() tea.Cmd {
	if m.find.active {
		m.closeFind()
		return nil
	}
	m.find.active = true
	m.find.input.SetValue(m.find.term)
	m.find.input.CursorEnd()
	m.find.input.Focus()
	m.updateFind(m.find.term)
	return textinput.Blink
}

// closeFind hides the prompt and forgets the term and its matches.
func (m *Model) closeFind() {
	m.find.active = false
	m.find.input.Blur()
	m.find.term, m.find.hits, m.find.idx = "", nil, 0
	m.items = nil
}

// findKey handles keys while the find prompt is open.
func (m *Model) findKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+c":
		m.closeFind()
		return nil
	case "enter":
		m.find.active = false
		m.find.input.Blur()
		return nil
	}
	var cmd tea.Cmd
	m.find.input, cmd = m.find.input.Update(msg)
	m.updateFind(m.find.input.Value())
	return cmd
}

// updateFind recomputes the matches for term and moves to the first one.
func (m *Model) updateFind(term string) {
	m.find.term = term
	m.find.hits, m.find.idx = nil, 0
	m.find.lines = m.mode == modeDetail || m.mode == modeVisual
	if strings.TrimSpace(term) == "" {
		m.items = nil
		return
	}
	if m.find.lines {
		r, ok := m.current()
		if !ok {
			return
		}
		w := max(m.width-1, 20)
		for i, l := range strings.Split(ansi.Strip(m.detailContent(r, w)), "\n") {
			if containsFold(l, term) {
				m.find.hits = append(m.find.hits, i)
			}
		}
		if len(m.find.hits) > 0 {
			m.detail.SetYOffset(max(m.find.hits[0]-2, 0))
		}
		return
	}
	for i, r := range m.results {
		if resultMatches(r, term) {
			m.find.hits = append(m.find.hits, i)
		}
	}
	m.items = nil
	if len(m.find.hits) > 0 {
		m.jump(m.find.hits[0])
	}
}

// findJump moves d matches forward (or back) and selects the match.
func (m *Model) findJump(d int) tea.Cmd {
	if strings.TrimSpace(m.find.term) == "" {
		return nil
	}
	if len(m.find.hits) == 0 {
		return m.setFlash("no matches for " + m.find.term)
	}
	n := len(m.find.hits)
	m.find.idx = ((m.find.idx+d)%n + n) % n
	hit := m.find.hits[m.find.idx]
	if m.find.lines {
		m.detail.SetYOffset(max(hit-2, 0))
		return nil
	}
	m.jump(hit)
	return nil
}

// recomputeFind refreshes the match list without moving the selection, so a
// find keeps working when the results behind it change (a page loading, a
// refresh, the history).
func (m *Model) recomputeFind() {
	if strings.TrimSpace(m.find.term) == "" {
		m.find.hits = nil
		return
	}
	var hits []int
	for i, r := range m.results {
		if resultMatches(r, m.find.term) {
			hits = append(hits, i)
		}
	}
	m.find.hits = hits
	if m.find.idx >= len(hits) {
		m.find.idx = 0
	}
}

// resultMatches reports whether a result contains term, ignoring case.
func resultMatches(r engine.Result, term string) bool {
	if containsFold(r.Title, term) || containsFold(r.Snippet, term) || containsFold(r.URL, term) || containsFold(r.Meta, term) {
		return true
	}
	for _, d := range r.Details {
		if containsFold(d.Value, term) {
			return true
		}
	}
	return false
}

func containsFold(s, term string) bool {
	return term != "" && strings.Contains(strings.ToLower(s), strings.ToLower(term))
}

// findView renders the find prompt in place of the search bar.
func (m *Model) findView(width int) string {
	val := []rune(m.find.input.Value())
	pos := min(m.find.input.Position(), len(val))
	at, after := " ", ""
	if pos < len(val) {
		at, after = string(val[pos]), string(val[pos+1:])
	}
	line := m.st.accent.Render("/") + m.st.snippet.Render(string(val[:pos])) +
		m.st.accent.Underline(true).Render(at) + m.st.snippet.Render(after)
	status := ""
	switch {
	case strings.TrimSpace(m.find.term) == "":
		status = m.st.muted.Render("  type to search this view")
	case len(m.find.hits) == 0:
		status = m.st.muted.Render("  no matches")
	default:
		status = m.st.muted.Render("  " + itoa(m.find.idx+1) + "/" + itoa(len(m.find.hits)) + " matches")
	}
	return ansi.Truncate(line+status, max(width, 1), "")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// ---------------------------------------------------------------- images

// imagesCmd switches the pane to image results for the current query, or back
// to web results when it already shows images.
func (m *Model) imagesCmd() tea.Cmd {
	text := strings.TrimSpace(m.plan.Query.Text)
	if text == "" {
		text = strings.TrimSpace(m.input.Value())
	}
	if text == "" {
		return m.setFlash("type a query first")
	}
	if m.plan.Query.Kind == engine.KindImages {
		m.opts.Kind = engine.KindWeb
		m.opts.Engine = ""
		m.opts.Page = 1
		m.stripBang()
		return tea.Batch(m.search(text), m.setFlash("web results"))
	}
	e, ok := m.app.Reg.ImagesEngine(m.currentEngine())
	if !ok {
		return m.setFlash("no configured engine can search images")
	}
	m.opts.Kind = engine.KindImages
	m.opts.Engine = e.Name()
	m.opts.Page = 1
	m.stripBang()
	return tea.Batch(m.search(text), m.setFlash("images · "+m.app.Reg.Display(e.Name())))
}

// fetchAnswer asks the engine for its AI summary of the question.
func (m *Model) fetchAnswer(plan app.Plan, rs []engine.Result) tea.Cmd {
	a, d := m.app, m.timeout()
	id := m.searchID
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		defer cancel()
		return answerMsg{pid: m.pid, id: id, ans: a.Answer(ctx, &plan, rs)}
	}
}

// fetchThumb downloads an image preview, once per URL.
func (m *Model) fetchThumb(u string) tea.Cmd {
	if u == "" {
		return nil
	}
	if _, ok := m.thumbs[u]; ok {
		return nil
	}
	a, d := m.app, m.timeout()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		defer cancel()
		b, _, err := a.Reg.Client().Do(ctx, engine.Request{URL: u, Headers: map[string]string{"Accept": "image/*"}})
		return thumbMsg{pid: m.pid, url: u, data: b, err: err}
	}
}

// ------------------------------------------------------- channels/sources

// nixNext is the shift+tab action: the next channel for package searches, the
// next configuration source for option searches.
func (m *Model) nixNext() tea.Cmd {
	switch m.plan.Query.Kind {
	case engine.KindPackages:
		return m.cycleChannel(1)
	case engine.KindOptions:
		return m.cycleSource(1)
	}
	return m.setFlash("shift+tab cycles channels or configuration sources in nix searches (:type packages / :type options)")
}

// cycleChannel moves to the next (or previous) nix channel and re-runs the
// search, the way the channel selector on search.nixos.org does.
func (m *Model) cycleChannel(d int) tea.Cmd {
	kind := m.plan.Query.Kind
	if kind != engine.KindPackages && kind != engine.KindOptions {
		return m.setFlash("channels apply to nix searches: :type packages or :type options")
	}
	cur, err := engine.NormalizeChannel(m.opts.Channel)
	if err != nil {
		cur = engine.NixChannels[0]
	}
	i := 0
	for j, c := range engine.NixChannels {
		if c == cur {
			i = j
		}
	}
	n := len(engine.NixChannels)
	next := engine.NixChannels[((i+d)%n+n)%n]
	m.opts.Channel = next
	m.opts.Page = 1
	m.stripBang()
	return tea.Batch(m.search(m.plan.Query.Text), m.setFlash("channel · "+next))
}

// cycleSource moves between NixOS, Home Manager and nix-darwin options.
func (m *Model) cycleSource(d int) tea.Cmd {
	if m.plan.Query.Kind != engine.KindOptions {
		return m.setFlash("sources apply to option searches: :type options")
	}
	cur, err := engine.NormalizeSource(m.opts.Source)
	if err != nil {
		cur = engine.NixSources[0]
	}
	i := 0
	for j, s := range engine.NixSources {
		if s == cur {
			i = j
		}
	}
	n := len(engine.NixSources)
	next := engine.NixSources[((i+d)%n+n)%n]
	m.opts.Source = next
	m.opts.Page = 1
	m.stripBang()
	return tea.Batch(m.search(m.plan.Query.Text), m.setFlash("source · "+next))
}

// channelName is the channel the current results came from.
func (m *Model) channelName() string {
	ch, err := engine.NormalizeChannel(m.plan.Query.Channel)
	if err != nil || (m.plan.Query.Kind != engine.KindPackages && m.plan.Query.Kind != engine.KindOptions) {
		return ""
	}
	return ch
}

// sourceName is the option source the current results came from.
func (m *Model) sourceName() string {
	if m.plan.Query.Kind != engine.KindOptions {
		return ""
	}
	src, err := engine.NormalizeSource(m.plan.Query.Source)
	if err != nil {
		return ""
	}
	return src
}
