package tui

import (
	"fmt"
	"net/url"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/heywoodlh/search-tui/internal/config"
	"github.com/heywoodlh/search-tui/internal/engine"
	"github.com/heywoodlh/search-tui/internal/imgart"
	"github.com/heywoodlh/search-tui/internal/login"
	"github.com/heywoodlh/search-tui/internal/safe"
)

type layoutInfo struct {
	inputH, answerH, peekH  int
	listTop                 int
	listH, listW            int
	statusH, errH           int
	compact, showDetailFull bool
}

func (m *Model) layout() layoutInfo {
	l := layoutInfo{inputH: 1}
	if m.height >= 12 {
		l.inputH = 2 // input + rule
	}
	if *m.app.Cfg.UI.StatusBar {
		l.statusH = 1
	}
	if m.err != nil {
		l.errH = 1
	}
	// Details are an on-demand full-width view; normal browsing never
	// allocates a permanent second column for an empty preview.
	l.listW = m.width
	l.showDetailFull = m.mode == modeDetail || m.mode == modeVisual
	// The top strip holds the AI summary of a "?" query (when the engine has
	// one) and the pinned peek at the selected result. There is no aggregate
	// summary of the whole result set.
	browsing := len(m.results) > 0 && !l.showDetailFull && m.mode != modeHelp
	// An image result already carries its title, size and page in the list, so
	// the peek strip would only repeat them and cost the previews their room.
	if browsing && m.height >= 9 && m.plan.Query.Kind != engine.KindImages {
		l.peekH = 4 // three peek lines plus a separate divider
	}
	if browsing && m.answer != nil && m.height >= 14 {
		if n := len(m.answerLines(max(m.width-4, 10))); n > 0 {
			l.answerH = n + 2 // label, text, divider
		}
	}
	l.listTop = l.inputH + l.answerH + l.peekH
	l.listH = max(m.height-l.listTop-l.statusH-l.errH, 0)
	// Keep room for the results themselves: give up the summary first, then
	// the peek, on short terminals.
	if l.listH < 4 && l.answerH > 0 {
		l.listTop, l.listH, l.answerH = l.listTop-l.answerH, l.listH+l.answerH, 0
	}
	if l.listH < 4 && l.peekH > 0 {
		l.listTop, l.listH, l.peekH = l.listTop-l.peekH, l.listH+l.peekH, 0
	}
	l.compact = l.listH < 10 || l.listW < 40
	return l
}

// answerLines wraps the AI summary to the given width.
func (m *Model) answerLines(w int) []string {
	if m.answer == nil {
		return nil
	}
	text := oneLine(m.answer.Text)
	if text == "" {
		return nil
	}
	lines := strings.Split(ansi.Wordwrap(text, w, ""), "\n")
	const maxLines = 8
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		lines[maxLines-1] = ansi.Truncate(lines[maxLines-1], max(w-1, 1), "") + "…"
	}
	return lines
}

// viewAnswer renders the AI summary block above the results.
func (m *Model) viewAnswer(l layoutInfo) string {
	lines := m.answerLines(max(m.width-4, 10))
	label := "AI summary"
	if m.answer.Kind == engine.AnswerInstant {
		label = "Answer"
	}
	if m.answer.Engine != "" {
		label += " · " + m.answer.Engine
	}
	if n := len(m.answer.Sources); n > 0 {
		label += fmt.Sprintf(" · %d source", n)
		if n > 1 {
			label += "s"
		}
	}
	out := []string{" " + m.st.sumTitle.Render(ansi.Truncate(label, max(m.width-2, 10), "…"))}
	for _, ln := range lines {
		out = append(out, " "+m.st.snippet.Render(ln))
	}
	for len(out) < l.answerH-1 {
		out = append(out, "")
	}
	out = append(out, m.st.border.Render(strings.Repeat("─", max(m.width, 1))))
	return strings.Join(out, "\n")
}

func (m *Model) listHeight() int { return max(m.layout().listH, 1) }

func (m *Model) resize() {
	badge := lipgloss.Width(m.badgeText())
	m.input.Width = max(m.width-badge-3, 5)
	// The help is a floating window: size its viewport to the box.
	bw, bh := m.helpBox()
	m.help.Width, m.help.Height = max(bw-2, 10), max(bh-2, 4)
	m.refreshDetail()
	m.refreshHelp()
}

// ---------------------------------------------------------------- list

func (m *Model) contentWidth() int { return max(m.layout().listW-3, 8) }

func (m *Model) renderItems() [][]string {
	w := m.contentWidth()
	if m.items != nil && m.itemsWidth == w {
		return m.items
	}
	compact := m.layout().compact
	snipLines := m.app.Cfg.UI.SnippetLines
	items := make([][]string, len(m.results))
	for i, r := range m.results {
		var lines []string
		num := fmt.Sprintf("%d. ", i+1)
		lines = append(lines, num+ansi.Truncate(oneLine(r.Title), w-len(num), "…"))
		// An image result shows its thumbnail beside its facts; the selected
		// one expands with the rest of them and opens full size in the details.
		if r.Image != nil && !compact {
			lines = append(lines, m.imageItemRows(r, w, 6, i+1)...)
			items[i] = lines
			continue
		}
		sub := displayURL(r.URL)
		// Results that expand into details (nix packages and options, images)
		// show their meta line under the title instead of the URL, the way
		// the sites they come from do.
		expanded := r.Code == nil && len(r.Details) > 0
		if expanded && r.Meta != "" {
			sub = r.Meta
		}
		if r.Code != nil {
			sub = r.Code.Repo
			if r.Code.Line > 0 {
				sub += fmt.Sprintf(" · L%d", r.Code.Line)
			}
			if r.Code.Language != "" {
				sub += " · " + r.Code.Language
			}
		}
		ref := fmt.Sprintf("[%d] ", i+1) // link number for :open-link / :copy-link
		lines = append(lines, m.st.muted.Render(ref)+m.st.url.Render(ansi.Truncate(sub, max(w-len(ref), 1), "…")))
		if compact {
			items[i] = lines
			continue
		}
		if r.Meta != "" && r.Code == nil && !expanded {
			lines = append(lines, m.st.meta.Render(ansi.Truncate(r.Meta, w, "…")))
		}
		if r.Code != nil && len(r.Code.Fragments) > 0 {
			lines = append(lines, m.codeLines(engine.Focus(r.Code.Fragments[0], m.plan.Query.Text, snipLines+1), w, 0, false)...)
		} else if r.Snippet != "" {
			wrapped := strings.Split(ansi.Wordwrap(r.Snippet, w, ""), "\n")
			if len(wrapped) > snipLines {
				wrapped = wrapped[:snipLines]
				wrapped[snipLines-1] = ansi.Truncate(wrapped[snipLines-1], w-1, "") + "…"
			}
			for _, l := range wrapped {
				lines = append(lines, m.st.snippet.Render(l))
			}
		}
		// The selected result expands in place to show its details (nix
		// packages and options, image facts) instead of opening a second view.
		if i == m.sel && len(r.Details) > 0 {
			lines = append(lines, m.detailRows(r, w, 9)...)
		}
		items[i] = lines
	}
	m.items, m.itemsWidth = items, w
	return items
}

// detailRows renders a result's labelled facts as indented rows.
func (m *Model) detailRows(r engine.Result, w, maxLines int) []string {
	var out []string
	for _, d := range r.Details {
		label := "    " + d.Label + ": "
		avail := max(w-len(label), 8)
		for k, part := range strings.Split(ansi.Wordwrap(d.Value, avail, ""), "\n") {
			if len(out) >= maxLines {
				out = append(out, m.st.muted.Render("    ⋮"))
				return out
			}
			if k == 0 {
				out = append(out, m.st.muted.Render(label)+m.st.snippet.Render(part))
				continue
			}
			out = append(out, strings.Repeat(" ", len(label))+m.st.snippet.Render(part))
		}
	}
	return out
}

// highlightMatch renders s with every occurrence of the find term marked.
func (m *Model) highlightMatch(s string, base lipgloss.Style) string {
	term := m.find.term
	if term == "" {
		return base.Render(s)
	}
	var b strings.Builder
	lower, lt := strings.ToLower(s), strings.ToLower(term)
	for {
		i := strings.Index(lower, lt)
		if i < 0 {
			b.WriteString(base.Render(s))
			return b.String()
		}
		b.WriteString(base.Render(s[:i]))
		b.WriteString(m.st.match.Render(s[i : i+len(term)]))
		s, lower = s[i+len(term):], lower[i+len(term):]
	}
}

// codeLines renders a fragment with line numbers. When wrap is false lines
// are truncated, otherwise hard-wrapped (for narrow detail views).
func (m *Model) codeLines(f engine.Fragment, w, maxLines int, wrap bool) []string {
	var out []string
	src := strings.Split(strings.ReplaceAll(f.Text, "\t", "    "), "\n")
	gutter := 5
	for j, l := range src {
		if maxLines > 0 && len(out) >= maxLines {
			out = append(out, m.st.muted.Render("     ⋮"))
			break
		}
		num := "    "
		if f.Line > 0 {
			num = fmt.Sprintf("%4d", f.Line+j)
		}
		cw := max(w-gutter-1, 4)
		if wrap {
			for k, part := range strings.Split(ansi.Hardwrap(l, cw, true), "\n") {
				n := num
				if k > 0 {
					n = "   ↪"
				}
				out = append(out, m.st.lineNo.Render(n+"│")+" "+m.st.code.Render(part))
			}
		} else {
			out = append(out, m.st.lineNo.Render(num+"│")+" "+m.st.code.Render(ansi.Truncate(l, cw, "…")))
		}
	}
	return out
}

func (m *Model) sepLines() int {
	if m.layout().compact {
		return 0
	}
	return 1
}

func (m *Model) itemStarts() []int {
	items := m.renderItems()
	starts := make([]int, len(items)+1)
	sep := m.sepLines()
	for i, it := range items {
		starts[i+1] = starts[i] + len(it) + sep
	}
	return starts
}

func (m *Model) itemHeightGuess() int {
	items := m.renderItems()
	if len(items) == 0 {
		return 1
	}
	return max(len(items[0])+m.sepLines(), 1)
}

func (m *Model) itemAtLine(line int) int {
	starts := m.itemStarts()
	for i := 0; i < len(starts)-1; i++ {
		if line >= starts[i] && line < starts[i+1] {
			return i
		}
	}
	return -1
}

func (m *Model) ensureVisible() {
	if len(m.results) == 0 {
		m.offset = 0
		return
	}
	starts := m.itemStarts()
	h := m.listHeight()
	top, bottom := starts[m.sel], starts[m.sel+1]-m.sepLines()
	if top < m.offset {
		m.offset = top
	}
	if bottom > m.offset+h {
		m.offset = bottom - h
	}
	total := starts[len(starts)-1]
	m.offset = max(min(m.offset, total-h), 0)
}

func (m *Model) viewList(l layoutInfo) string {
	if len(m.results) == 0 {
		return m.viewEmpty(l)
	}
	items := m.renderItems()
	sep := m.sepLines()
	var all []string
	for i, it := range items {
		for j, line := range it {
			prefix := "  "
			if i == m.sel {
				prefix = m.st.bar.Render(m.st.selBar) + " "
				if j == 0 {
					line = m.highlightMatch(line, m.st.selTitle)
				}
			} else if j == 0 {
				line = m.highlightMatch(line, m.st.title)
			}
			if j == 0 && m.hint.active {
				if label, ok := m.hint.byIdx[i]; ok {
					// Typed characters are dimmed; the rest is what to type.
					typed := ""
					if strings.HasPrefix(label, m.hint.typed) {
						typed, label = m.hint.typed, label[len(m.hint.typed):]
					}
					line = m.st.muted.Render(typed) + m.st.key.Underline(true).Render(label) + " " + line
				}
			}
			all = append(all, prefix+line)
		}
		for s := 0; s < sep; s++ {
			all = append(all, "")
		}
	}
	end := min(m.offset+l.listH, len(all))
	vis := all[min(m.offset, end):end]
	for len(vis) < l.listH {
		vis = append(vis, "")
	}
	return lipgloss.NewStyle().Width(l.listW).MaxWidth(l.listW).Render(strings.Join(vis, "\n"))
}

func (m *Model) viewEmpty(l layoutInfo) string {
	w := l.listW
	var lines []string
	switch {
	case m.loading:
		lines = append(lines, "  "+m.spinner.View()+" searching "+m.plan.Engine.Name()+"…")
	case m.plan.Engine != nil && m.err == nil:
		lines = append(lines, m.st.muted.Render("  No results."))
	default:
		tips := []string{
			m.st.accent.Render("search") + m.st.muted.Render(" — press ctrl+l (or i) to type a query"),
			"",
			m.st.muted.Render("Bangs pick an engine:"),
			"  !ddg duckduckgo   !b bing   !w wikipedia",
			"  !so stackoverflow   !hn hackernews",
			"  !gh repos   !ghc code   !ghi issues   !sg sourcegraph",
			"  !yt !aw !nix !hm !mdn … open in your browser",
			"  !g !k !br search in-app once configured, else open the site",
			"",
			m.st.muted.Render("ctrl+e writes the query in $EDITOR · esc then ? for help (every binding and bang lives there)"),
		}
		for _, t := range tips {
			lines = append(lines, "  "+ansi.Truncate(t, max(w-2, 1), "…"))
		}
	}
	if len(lines) > l.listH {
		lines = lines[:l.listH]
	}
	for len(lines) < l.listH {
		lines = append(lines, "")
	}
	return lipgloss.NewStyle().Width(w).MaxWidth(w).Render(strings.Join(lines, "\n"))
}

// ---------------------------------------------------------------- peek

func (m *Model) compactPeek() []string {
	r, ok := m.current()
	if !ok {
		return nil
	}
	w := max(m.width-4, 1)
	third := displayURL(r.URL)
	if r.Code == nil && len(r.Details) > 0 && r.Meta != "" {
		third = r.Meta
	}
	snippet := oneLine(r.Snippet)
	if snippet == "" && r.Image != nil {
		snippet = r.Image.Source
	}
	return []string{
		" " + m.st.selTitle.Render(ansi.Truncate(r.Title, w, "…")),
		" " + m.st.snippet.Render(ansi.Truncate(snippet, w, "…")),
		" " + m.st.muted.Render(fmt.Sprintf("[%d] ", m.sel+1)) + m.st.url.Render(ansi.Truncate(third, max(w-6, 1), "…")),
	}
}

// ---------------------------------------------------------------- detail

// imageArt renders an image result's preview as coloured half-blocks. The
// bytes are downloaded once per URL (fetchThumb) and decoded here, which is
// cheap for the thumbnails image engines return.
func (m *Model) imageArt(im *engine.Image, w, maxRows int) []string {
	if im == nil || m.app.Cfg.LowPower || w < 8 || maxRows < 2 {
		return nil
	}
	u := im.Thumb
	if u == "" {
		u = im.Full
	}
	if u == "" {
		return nil
	}
	data, ok := m.thumbs[u]
	switch {
	case !ok:
		return []string{m.st.muted.Render("loading preview…")}
	case len(data) == 0:
		return []string{m.st.muted.Render("(no preview available)")}
	}
	img, err := imgart.Decode(data)
	if err != nil {
		return []string{m.st.muted.Render("(preview: " + strings.TrimSpace(im.Format+" "+err.Error()) + ")")}
	}
	cols, rows := imgart.Fit(img, w, maxRows)
	art := imgart.Render(img, cols, rows)
	if len(art) == 0 {
		return nil
	}
	return art
}

// imageArtSized renders a thumbnail at exactly w columns by h rows, padding
// short art so rows can be placed beside text.
func (m *Model) imageArtSized(im *engine.Image, w, h int) []string {
	if im == nil || m.app.Cfg.LowPower || w < 4 || h < 2 {
		return nil
	}
	u := im.Thumb
	if u == "" {
		u = im.Full
	}
	if u == "" {
		return nil
	}
	data, ok := m.thumbs[u]
	if !ok || len(data) == 0 {
		return nil
	}
	img, err := imgart.Decode(data)
	if err != nil {
		return nil
	}
	cols, rows := imgart.Fit(img, w, h)
	art := imgart.Render(img, cols, rows)
	if len(art) == 0 {
		return nil
	}
	out := make([]string, h)
	for i := range out {
		line := ""
		if i < len(art) {
			line = art[i]
		}
		if pad := w - lipgloss.Width(line); pad > 0 {
			line += strings.Repeat(" ", pad)
		}
		out[i] = line
	}
	return out
}

// imageItemRows draws an image result as a thumbnail beside its facts, so a
// page of image results shows as many small previews, and the selected one
// opens full size in the details.
func (m *Model) imageItemRows(r engine.Result, w, rows, n int) []string {
	artW := min(26, max(w/4, 10))
	textW := max(w-artW-6, 8)
	ref := fmt.Sprintf("[%d] ", n)
	var text []string
	if r.Meta != "" {
		text = append(text, m.st.muted.Render(ref)+m.st.meta.Render(ansi.Truncate(r.Meta, max(textW-len(ref), 4), "…")))
	}
	if r.Image != nil && r.Image.Source != "" {
		text = append(text, m.st.url.Render(ansi.Truncate(displayURL(r.Image.Source), textW, "…")))
	}
	art := m.imageArtSized(r.Image, artW, rows)
	if art == nil {
		// No preview yet: fall back to the text lines alone.
		out := []string{m.st.muted.Render("    (preview loading…)")}
		for _, t := range text {
			out = append(out, "    "+t)
		}
		return out
	}
	out := make([]string, rows)
	for i := 0; i < rows; i++ {
		right := ""
		if i < len(text) {
			right = text[i]
		}
		out[i] = "  " + art[i] + "  " + right
	}
	return out
}

// prefetchThumbs downloads the previews of the image results on screen.
func (m *Model) prefetchThumbs() []tea.Cmd {
	if m.app.Cfg.LowPower || m.plan.Query.Kind != engine.KindImages {
		return nil
	}
	var cmds []tea.Cmd
	seen := map[string]bool{}
	for i, r := range m.results {
		if i >= 30 || r.Image == nil {
			continue
		}
		u := r.Image.Thumb
		if u == "" {
			u = r.Image.Full
		}
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		if c := m.fetchThumb(u); c != nil {
			cmds = append(cmds, c)
		}
	}
	return cmds
}

// prefetchArt downloads the preview of the selected image result when its
// details are on screen.
func (m *Model) prefetchArt() tea.Cmd {
	if m.app.Cfg.LowPower || m.mode != modeDetail {
		return nil
	}
	r, ok := m.current()
	if !ok || r.Image == nil {
		return nil
	}
	u := r.Image.Thumb
	if u == "" {
		u = r.Image.Full
	}
	if _, ok := m.thumbs[u]; ok {
		return nil
	}
	return m.fetchThumb(u)
}

func (m *Model) refreshDetail() {
	l := m.layout()
	w, h := m.width-1, l.listH
	if w < 4 || h < 1 {
		return
	}
	m.detail.Width, m.detail.Height = w, h
	r, ok := m.current()
	if !ok {
		m.detail.SetContent(m.st.muted.Render("No result selected."))
		return
	}
	m.detail.SetContent(m.detailContent(r, w))
}

func (m *Model) detailContent(r engine.Result, w int) string {
	var b []string
	add := func(s ...string) { b = append(b, s...) }
	wrap := func(s string) []string { return strings.Split(ansi.Wordwrap(s, w, ""), "\n") }
	for _, l := range wrap(r.Title) {
		add(m.st.selTitle.Render(l))
	}
	add(m.st.muted.Render(fmt.Sprintf("[%d] ", m.sel+1)) + m.st.url.Render(ansi.Hardwrap(r.URL, max(w-6, 8), true)))
	if r.Meta != "" {
		for _, l := range wrap(r.Meta) {
			add(m.st.meta.Render(l))
		}
	}
	add("")
	if im := r.Image; im != nil {
		add(m.imageArt(im, max(w-2, 10), min(max(m.height-12, 6), 22))...)
		add("")
	}
	if r.Code != nil {
		if len(r.Code.Fragments) == 0 && r.Snippet != "" {
			add(wrap(r.Snippet)...)
		}
		for i, f := range r.Code.Fragments {
			if i > 0 {
				add(m.st.muted.Render("     ⋯"))
			}
			add(m.codeLines(f, w, 0, true)...)
		}
		add("", m.st.muted.Render(ansi.Wordwrap(fmt.Sprintf("%s open file in editor · %s open in browser", m.keys.first(ActEdit), m.keys.first(ActOpen)), w, "")))
		return strings.Join(b, "\n")
	}
	if r.Snippet != "" {
		add(wrap(r.Snippet)...)
		add("")
	}
	if r.Image != nil {
		// An image is not a page: show its facts instead of fetching the
		// picture as if it were HTML.
		for _, d := range r.Details {
			add(m.st.muted.Render(d.Label+": ") + ansi.Hardwrap(d.Value, max(w-len(d.Label)-2, 8), true))
		}
		add("")
		add(m.st.muted.Render(ansi.Wordwrap(fmt.Sprintf("%s open the image · %s open the source page in the browser · %s copy the URL",
			m.keys.first(ActOpen), m.keys.first(ActOpenSearchPage), m.keys.first(ActYankURL)), w, "")))
		return strings.Join(b, "\n")
	}
	if p, ok := m.pages[r.URL]; ok {
		if len(p.Summary) > 0 {
			add(m.st.sumTitle.Render("Page summary"))
			for _, s := range p.Summary {
				lines := wrap(m.st.bullet + " " + s.Text)
				for i := 1; i < len(lines); i++ {
					lines[i] = "  " + lines[i]
				}
				add(lines...)
			}
			add("")
		}
		add(m.st.sumTitle.Render("Page"), m.st.border.Render(strings.Repeat("─", max(w, 1))))
		nums := m.pageLinkNumbers()
		md := m.renderPageLinks(p.Markdown, nums)
		limit := 400
		if m.app.Cfg.LowPower {
			limit = 120
		}
		mdLines := strings.Split(md, "\n")
		if len(mdLines) > limit {
			mdLines = append(mdLines[:limit], "…", m.st.muted.Render(fmt.Sprintf("(truncated; press %s to read it all in $EDITOR)", m.keys.first(ActEdit))))
		}
		for _, l := range mdLines {
			if strings.HasPrefix(l, "#") {
				add(m.st.title.Render(ansi.Wordwrap(l, w, "")))
				continue
			}
			add(wrap(l)...)
		}
		if links := m.links()[len(m.results):]; len(links) > 0 {
			add("", m.st.sumTitle.Render("Links")+m.st.muted.Render(" (:open-link N, :copy-link N)"))
			for _, l := range links {
				add(ansi.Truncate(m.st.muted.Render(fmt.Sprintf("[%d] ", l.n))+m.st.url.Render(l.url), w, "…"))
			}
		}
	} else if err, ok := m.pageErrs[r.URL]; ok {
		add(m.st.err.Render(ansi.Wordwrap("page fetch failed: "+err.Error(), w, "")))
	} else if m.busy != "" {
		add(m.st.muted.Render(m.busy))
	} else {
		add(m.st.muted.Render(ansi.Wordwrap(fmt.Sprintf("%s read in $EDITOR · %s open in browser · %s copy URL",
			m.keys.first(ActEdit), m.keys.first(ActOpen), m.keys.first(ActYankURL)), w, "")))
	}
	return strings.Join(b, "\n")
}

func (m *Model) viewDetail(l layoutInfo, w int) string {
	content := m.detail.View()
	if m.mode == modeVisual {
		content = m.visualView(w, l.listH)
	}
	return lipgloss.NewStyle().Width(w).MaxWidth(w).Height(l.listH).MaxHeight(l.listH).Render(content)
}

// ---------------------------------------------------------------- help

func (m *Model) refreshHelp() {
	w := max(m.help.Width-2, 10)
	var b []string
	m.helpSections = map[string]int{}
	section := func(topic, title string, lines ...string) {
		if len(b) > 0 {
			b = append(b, "")
		}
		m.helpSections[topic] = len(b)
		b = append(b, m.st.accent.Render(title))
		b = append(b, lines...)
	}
	section("keys", "Keybindings"+m.st.muted.Render(" (configure in [keys]; counts like 5j and 3G work)"))
	b = append(b, "")
	for _, kv := range m.keys.helpLines() {
		k := m.st.key.Render(kv[0])
		pad := strings.Repeat(" ", max(24-lipgloss.Width(k), 1))
		b = append(b, ansi.Truncate(k+pad+kv[1], w, "…"))
	}
	section("insert", "Insert mode (search bar)",
		"enter search · esc normal mode · ↑/↓ history · ctrl+w delete word",
		"typing ! opens a dropdown of matching bangs (↑/↓, tab or enter completes) · tab opens the engine picker · ctrl+e compose in $EDITOR",
		"a query ending in ? asks for an answer above the results",
		"the engine that answers is [summary] engine (brave: Answers plan, duckduckgo: no key); unset uses the search engine's own",
		"a local summary.command answers when no engine can · the results stay the ones you searched for")
	section("search", "Engine picker",
		"↑/↓, j/k or tab/shift+tab move · enter select · letter jumps · esc close",
		"Engines that need credentials appear once configured (:engines lists them)")
	section("find", "Find in view (/)",
		"Searches what is already on screen: result titles, URLs, snippets and details, or the open page's text",
		"n / N jump between matches · esc clears · / edits the pattern · a ? query asks the engine for an AI summary")
	section("images", "Image search (I)",
		"Searches images for the current query with the current engine when it supports images, otherwise bing or duckduckgo",
		"every result shows a thumbnail and its size · the selected one opens full size in the results",
		"enter opens the picture with its details · o opens the image · O opens its page · I toggles back to web results")
	section("nix", "Nix packages and options (:type packages / :type options)",
		"Reads search.nixos.org directly; the selected result expands in place with the details the site shows",
		"shift+tab switches channel (packages) or NixOS / Home Manager / nix-darwin (options)",
		"bangs: !nixpkgs for packages, !nixopt for options · :channel and :source set them by name")
	section("hints", "Hints (f / F)",
		"f labels every visible result; type a label to jump to it and show its details",
		"F does the same but opens the result in the browser · esc cancels")
	section("visual", "Visual mode (v / V)",
		"Select text in the selected result's details, then y to copy it (Y copies whole lines)",
		"h j k l · w b e · 0 ^ $ · gg G · ctrl+d ctrl+u · f F t T {char}, ; and , repeat",
		"counts (3w) · o swaps ends · v/V switch character/line selection · esc cancels")
	section("panes", "Panes (ctrl+w …)",
		"s split · v vsplit · n new empty pane · h/j/k/l or arrows focus · w/W next/previous",
		"q or c close · o only · T move to a new tab · + - resize height · < > width",
		"_ | maximise · = equal sizes · q closes the pane when several are open")
	section("tabs", "Tabs",
		"gt / gT next / previous tab · Ngt tab N · :tabnew · :tabclose · click a tab to switch")
	section("commands", "Commands (:)",
		m.st.muted.Render("tab completes · ↑/↓ history · abbreviations like :sp :vs :tabn work · :N jumps to result N"),
		m.st.muted.Render("modifiers: :vertical / :aboveleft / :belowright / :tab {cmd}, e.g. :vert new rust"))
	for _, c := range commands {
		name := ":" + c.name
		if c.usage != "" {
			name += " " + c.usage
		}
		k := m.st.key.Render(name)
		pad := strings.Repeat(" ", max(28-lipgloss.Width(k), 1))
		desc := c.desc
		if len(c.aliases) > 0 {
			desc += m.st.muted.Render(" (" + strings.Join(c.aliases, ", ") + ")")
		}
		b = append(b, ansi.Truncate(k+pad+desc, w, "…"))
	}
	section("login", "Logging in (:login {provider})",
		m.st.muted.Render("credentials are saved in "+config.AuthPath()+" (0600) and used when the engine has none configured"),
		m.st.muted.Render("a token_file / api_key_file / password_file the config names is rewritten too, so it never goes stale"))
	for _, p := range login.Providers() {
		name := m.st.key.Render(p.Engine)
		pad := strings.Repeat(" ", max(12-lipgloss.Width(name), 1))
		how := "API key"
		if p.Method == login.MethodDevice {
			how = "device flow"
		}
		b = append(b, ansi.Truncate(name+pad+m.st.muted.Render(how+" · "+p.Docs), w, "…"))
		for _, n := range p.Notes {
			b = append(b, strings.Split(ansi.Wordwrap("  "+n, w, ""), "\n")...)
		}
	}
	section("mouse", "Mouse",
		"wheel scrolls · click selects · click again for details · click a pane to focus it · click the query to edit")
	section("bangs", "Bangs")
	var bangs []string
	for _, e := range m.app.Bangs.List() {
		bangs = append(bangs, e.Bang)
	}
	b = append(b, strings.Split(ansi.Wordwrap(strings.Join(bangs, " "), w, ""), "\n")...)
	if p := m.app.Cfg.Path(); p != "" {
		b = append(b, "", m.st.muted.Render("config: "+p))
	}
	m.help.SetContent(lipgloss.NewStyle().Padding(0, 2).Render(strings.Join(b, "\n")))
}

// ---------------------------------------------------------------- frame

func (m *Model) badgeText() string {
	name := m.app.Cfg.DefaultEngine
	kind := ""
	if m.plan.Engine != nil {
		name = m.plan.Engine.Name()
		kind = string(m.plan.Query.Kind)
	} else if m.opts.Engine != "" {
		name = m.opts.Engine
	}
	if m.opts.Kind != "" && m.plan.Engine == nil {
		kind = string(m.opts.Kind)
	}
	label := m.app.Reg.Display(name)
	// The kind is only worth showing when the engine has several: "nixpkgs"
	// and "nixpkgs:configuration" already say what they search.
	if kind != "" && kind != string(engine.KindWeb) && len(m.app.Reg.Info(m.currentEngine()).Kinds) > 1 {
		label += "·" + kind
	}
	if m.width < 40 && len(label) > 10 {
		label = label[:10]
	}
	return m.st.badge.Render(label) + " " + m.st.muted.Render(m.st.sep)
}

func (m *Model) viewHeader(l layoutInfo) string {
	badge := m.badgeText() + " "
	field := m.inputView(m.width - lipgloss.Width(badge) - 1)
	if m.find.active {
		field = m.findView(m.width - lipgloss.Width(badge) - 1)
	}
	line := badge + field
	line = ansi.Truncate(line, m.width, "")
	if l.inputH > 1 {
		rule := m.st.border
		if m.focused && m.multi {
			rule = m.st.bar // highlight the focused pane
		}
		return line + "\n" + rule.Render(strings.Repeat("─", max(m.width, 1)))
	}
	return line
}

func (m *Model) View() string {
	if m.width <= 0 || m.height <= 0 {
		return ""
	}
	lines := strings.Split(m.render(), "\n")
	if len(lines) > m.height {
		lines = lines[:m.height]
	}
	lines = m.overlayPicker(lines)
	lines = m.overlayBangMenu(lines)
	if m.mode == modeHelp {
		lines = m.overlayHelp(lines)
	}
	// Fill the frame to the terminal height: a frame that shrinks (help or
	// picker closing, an image list replacing the peek strip) would otherwise
	// leave the rows it no longer draws showing the previous frame.
	for len(lines) < m.height {
		lines = append(lines, "")
	}
	return strings.Join(lines, "\n")
}

func (m *Model) render() string {
	l := m.layout()
	var parts []string
	parts = append(parts, m.viewHeader(l))
	if l.answerH > 0 {
		parts = append(parts, m.viewAnswer(l))
	}
	if l.peekH > 0 {
		lines := m.compactPeek()
		for len(lines) < l.peekH-1 {
			lines = append(lines, "")
		}
		lines = append(lines, m.st.border.Render(strings.Repeat("─", max(m.width, 1))))
		parts = append(parts, strings.Join(lines, "\n"))
	}
	if l.listH > 0 {
		if l.showDetailFull {
			parts = append(parts, m.viewDetail(l, m.width))
		} else {
			parts = append(parts, m.viewList(l))
		}
	}
	if l.errH > 0 {
		parts = append(parts, m.st.err.Render(ansi.Truncate(" ✗ "+oneLine(safe.Line(m.err.Error())), m.width, "…")))
	}
	if l.statusH > 0 {
		parts = append(parts, m.viewStatus())
	}
	return strings.Join(parts, "\n")
}

// viewStatus is the pane's own status line (like a vim window's): engine,
// query, position and activity. The focused pane's is drawn in the accent
// colour with a marker when several panes are open; others are muted.
func (m *Model) viewStatus() string {
	parts := []string{m.app.Reg.Display(m.currentEngine())}
	// A fallback is worth showing: the footer names the engine that answered
	// only because the one the user asked for failed.
	if m.plan.FallbackFrom != "" && m.plan.FallbackFrom != m.currentEngine() {
		parts[0] = m.app.Reg.Display(m.plan.FallbackFrom) + "→" + parts[0]
	}
	if k := m.plan.Query.Kind; k != "" && k != engine.KindWeb && len(m.app.Reg.Info(m.currentEngine()).Kinds) > 1 {
		parts[0] += "·" + string(k)
	}
	if ch := m.channelName(); ch != "" {
		parts = append(parts, "channel "+ch)
	}
	if src := m.sourceName(); src != "" {
		parts = append(parts, src)
	}
	if q := strings.TrimSpace(m.plan.Query.Text); q != "" {
		parts = append(parts, q)
	}
	if len(m.results) > 0 {
		pos := fmt.Sprintf("%d/%d", m.sel+1, len(m.results))
		if m.plan.Query.Page > 1 {
			pos += fmt.Sprintf(" p%d", m.plan.Query.Page)
		}
		parts = append(parts, pos)
	}
	switch {
	case m.loading:
		parts = append(parts, m.spinner.View()+" searching")
	case m.busy != "":
		parts = append(parts, m.spinner.View()+" "+m.busy)
	}
	marker, style := " ", m.st.statusBar
	switch {
	case m.focused && m.multi:
		marker, style = m.st.pointer, m.st.accent
	case !m.focused:
		style = m.st.muted
	}
	line := ansi.Truncate(marker+" "+strings.Join(parts, " · "), max(m.width, 1), "…")
	return style.Render(line + strings.Repeat(" ", max(m.width-lipgloss.Width(line), 0)))
}

// modeBadge names the focused pane's mode for the bottom line, like vim's
// "-- INSERT --".
func (m *Model) modeBadge() string {
	switch {
	case m.mode == modeVisual && m.vis.line:
		return m.st.modeDet.Render("V-LINE")
	case m.mode == modeVisual:
		return m.st.modeDet.Render("VISUAL")
	case m.hint.active && m.hint.open:
		return m.st.modeDet.Render("OPEN")
	case m.hint.active:
		return m.st.modeDet.Render("HINT")
	}
	if m.find.active {
		return m.st.modeDet.Render("FIND")
	}
	switch m.mode {
	case modeInsert:
		return m.st.modeIns.Render("INSERT")
	case modeDetail:
		return m.st.modeDet.Render("VIEW")
	case modeHelp:
		return m.st.modeDet.Render("HELP")
	}
	return m.st.modeNorm.Render("NORMAL")
}

// showcmd is the count and keys typed so far, like vim's 'showcmd'.
func (m *Model) showcmd() string {
	s := ""
	if m.count > 0 {
		s = fmt.Sprint(m.count)
	}
	s += strings.Join(m.pending, "")
	switch {
	case m.mode == modeVisual:
		s = fmt.Sprintf("%d:%d", m.vis.cur.row+1, m.vis.cur.col+1)
		if m.vis.line {
			a, b := m.vis.bounds()
			s += fmt.Sprintf(" (%d lines)", b.row-a.row+1)
		}
		s += " " + m.vis.pending
	case m.hint.active:
		s = m.hint.typed
	case m.windowPending:
		s = "^W"
	}
	return strings.TrimSpace(s)
}

// bottomLine is the line at the very bottom of the application: the mode
// at the left (like vim), pending keys, messages, and key hints at the
// right. The root renders it once for the focused pane.
func (m *Model) bottomLine(width int) string {
	left := " " + m.modeBadge()
	if sc := m.showcmd(); sc != "" {
		left += " " + m.st.statusBar.Render(sc)
	}
	left += " "
	avail := width - lipgloss.Width(left)
	var right string
	if m.flash != "" {
		right = m.st.statusBar.Render(ansi.Truncate(safe.Line(m.flash)+" ", max(avail, 0), "…"))
	} else {
		right = m.renderHints(m.statusHints(), avail)
	}
	fill := max(width-lipgloss.Width(left)-lipgloss.Width(right), 0)
	return ansi.Truncate(left+strings.Repeat(" ", fill)+right, width, "")
}

func (m *Model) statusHints() [][2]string {
	if m.find.active {
		return [][2]string{{"type", "search this view"}, {"enter", "accept"}, {"esc", "clear"}, {"↑↓", "match"}}
	}
	if m.bangMenu.open {
		return [][2]string{{"↑↓", "move"}, {"tab/enter", "complete"}, {"esc", "close"}}
	}
	if m.windowPending {
		return [][2]string{{"s", "split"}, {"v", "vsplit"}, {"hjkl", "focus"}, {"w", "next"}, {"q", "close"}, {"o", "only"}, {"esc", "cancel"}}
	}
	if m.picker.open {
		return [][2]string{{"↑↓/jk/tab", "move"}, {"enter", "select"}, {"esc", "close"}, {"letter", "jump"}}
	}
	if m.hint.active {
		return [][2]string{{"label", "jump"}, {"backspace", "undo"}, {"esc", "cancel"}}
	}
	if m.mode == modeVisual {
		return [][2]string{{"y", "copy"}, {"hjkl/w/b/e", "move"}, {"f/t", "find"}, {"o", "other end"}, {"v/V", "char/line"}, {"esc", "cancel"}}
	}
	switch m.mode {
	case modeInsert:
		return [][2]string{{"enter", "search"}, {"esc", "normal"}, {"!bang", "engines"}, {"tab", "engines"}, {"ctrl+e", "editor"}, {"↑↓", "history"}, {"ctrl+c", "quit"}}
	case modeDetail:
		// Y (copy code) stays a shortcut but is documented in the ? window.
		return append([][2]string{{m.keys.first(ActBack), "back"}}, m.keys.hints(ActOpen, ActEdit, ActYankURL, ActHelp)...)
	case modeHelp:
		return [][2]string{{"?/esc/q", "close"}, {"hjkl", "scroll"}, {"ctrl+d/u", "page"}}
	}
	// The bottom line carries only what the current view needs: the result
	// actions, pane commands, paging and help. Everything else (Y, enter,
	// tab, ...) is documented in the ? window.
	hs := m.keys.hints(ActSearch, ActFind, ActOpen, ActYankURL, ActEdit, ActImages)
	if k := m.keys.first(ActWindow); k != "" {
		label := "split"
		if m.multi {
			label = "panes"
		}
		hs = append(hs, [2]string{k, label})
	}
	// In a nix search, shift+tab is the selector the sites put on the page.
	if kind := m.plan.Query.Kind; kind == engine.KindPackages || kind == engine.KindOptions {
		if k := m.keys.first(ActNixNext); k != "" {
			label := "channel"
			if kind == engine.KindOptions {
				label = "configuration"
			}
			hs = append(hs, [2]string{k, label})
		}
	}
	return append(hs, m.keys.hints(ActNextPage, ActPrevPage, ActHelp, ActQuit)...)
}

func (m *Model) renderHints(hs [][2]string, avail int) string {
	bar := m.st.statusBar
	var out string
	w := 0
	for _, h := range hs {
		seg := bar.Render(" ") + m.st.key.Render(h[0])
		if h[1] != "" {
			seg += m.st.muted.Render(" " + h[1])
		}
		sw := lipgloss.Width(seg)
		if w+sw+1 > avail {
			break
		}
		out += seg
		w += sw
	}
	return out + bar.Render(" ")
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func displayURL(u string) string {
	p, err := url.Parse(u)
	if err != nil || p.Host == "" {
		return u
	}
	s := strings.TrimPrefix(p.Host, "www.") + p.EscapedPath()
	if p.RawQuery != "" {
		s += "?" + p.RawQuery
	}
	return strings.TrimSuffix(s, "/")
}

// inputView renders the search bar. The bubbles cursor uses reverse video
// (a background fill), so the cursor is drawn as an underlined accent
// character instead, keeping the terminal background untouched.
func (m *Model) inputView(width int) string {
	width = max(width, 1)
	val := []rune(m.input.Value())
	focused := m.input.Focused() && m.focused
	cursor := m.st.accent.Underline(true)
	if len(val) == 0 {
		ph := []rune(m.input.Placeholder)
		if len(ph) > width {
			ph = append(ph[:max(width-1, 0)], '…')
		}
		if !focused || len(ph) == 0 {
			return m.st.muted.Render(string(ph))
		}
		return cursor.Render(string(ph[:1])) + m.st.muted.Render(string(ph[1:]))
	}
	pos := min(m.input.Position(), len(val))
	start := 0
	if pos >= width {
		start = pos - width + 1
	}
	end := min(start+width, len(val))
	text := m.st.snippet
	if !focused {
		return text.Render(string(val[start:end]))
	}
	before := string(val[start:pos])
	at, after := " ", ""
	if pos < len(val) {
		at = string(val[pos])
		after = string(val[pos+1 : end])
	}
	return text.Render(before) + cursor.Render(at) + text.Render(after)
}
