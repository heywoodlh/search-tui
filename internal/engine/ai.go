package engine

import (
	"context"
	"net/url"
	"strings"
)

// AI summaries. A query that ends in "?" asks for an answer to the question,
// shown above the results the way Kagi's search page renders one. An engine
// with a documented summary endpoint implements AISummarizer (Brave's
// Summarizer API does); a configured summary.command answers for any engine,
// and when neither is available the TUI shows the results alone.

// Answer is an engine's AI summary of a question.
type Answer struct {
	// Text is the summary, in Markdown-ish plain text.
	Text string
	// Engine names the engine that produced it.
	Engine string
	// Model is the model or engine name the provider reports, if any.
	Model string
	// Sources are the pages the answer was derived from.
	Sources []string
}

// AISummarizer is implemented by engines that can answer a question.
type AISummarizer interface {
	// Summarize answers q, given the results already returned for it. It
	// returns (nil, nil) when the engine has no summary for this query.
	Summarize(ctx context.Context, q Query, rs []Result) (*Answer, error)
}

// ---------------------------------------------------------------- Brave

// Summarize asks Brave's Summarizer API, which is an add-on to the Search API
// subscription.
func (b *Brave) Summarize(ctx context.Context, q Query, _ []Result) (*Answer, error) {
	key, err := b.cfg.Secret(ctx, "api_key")
	if err != nil {
		return nil, err
	}
	if key == "" || strings.TrimSpace(q.Text) == "" {
		return nil, nil
	}
	v := url.Values{"key": {key}, "q": {q.Text}, "summary": {"1"}, "count": {"10"}}
	endpoint := b.summarizeURL
	if endpoint == "" {
		endpoint = "https://api.search.brave.com/res/v1/summarizer/search"
	}
	var resp struct {
		Status  string `json:"status"`
		Title   string `json:"title"`
		Summary []struct {
			Type string `json:"type"`
			Data string `json:"data"`
		} `json:"summary"`
		Summarizer struct {
			Summary []struct {
				Type string `json:"type"`
				Data string `json:"data"`
			} `json:"summary"`
		} `json:"summarizer"`
	}
	if err := b.client.JSON(ctx, Request{
		URL:     endpoint + "?" + v.Encode(),
		Headers: b.headers(map[string]string{"X-Subscription-Token": key}),
	}, &resp); err != nil {
		return nil, err
	}
	parts := resp.Summary
	if len(parts) == 0 {
		parts = resp.Summarizer.Summary
	}
	var sb strings.Builder
	for _, p := range parts {
		if p.Type == "token" || p.Type == "" {
			sb.WriteString(p.Data)
		}
	}
	text := strings.TrimSpace(sb.String())
	if text == "" {
		return nil, nil
	}
	return &Answer{Text: CleanText(text), Engine: b.name, Model: resp.Title}, nil
}
