package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// AI summaries. A query that ends in "?" asks the engine for its own answer
// to the question, shown above the results the way Kagi renders one. Engines
// without an AI summary simply do not implement AISummarizer, and the TUI
// then shows the results alone: the request fails silently, as asked.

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

// ---------------------------------------------------------------- Kagi

// kagiSummarizeAPI is Kagi's Summarizer API.
const kagiSummarizeAPI = "https://kagi.com/api/v1/summarize"

// Summarize asks Kagi to summarise the best result for the question. Kagi's
// search-page AI summary is produced by the same summariser.
func (k *Kagi) Summarize(ctx context.Context, q Query, rs []Result) (*Answer, error) {
	key, err := k.cfg.Secret(ctx, "api_key")
	if err != nil {
		return nil, err
	}
	if key == "" {
		return nil, nil // a Session Link cannot use the API
	}
	target := ""
	for _, r := range rs {
		if r.URL != "" && r.Code == nil {
			target = r.URL
			break
		}
	}
	body := map[string]any{"engine": "cecil", "summary_type": "summary"}
	if target != "" {
		body["url"] = target
	} else if q.Text != "" {
		body["text"] = q.Text
	} else {
		return nil, nil
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	endpoint := k.summarizeURL
	if endpoint == "" {
		endpoint = kagiSummarizeAPI
	}
	var resp struct {
		Data *struct {
			Output string `json:"output"`
			Engine string `json:"engine"`
		} `json:"data"`
		Errors []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	raw, _, err := k.client.Do(ctx, Request{
		Method: http.MethodPost,
		URL:    endpoint,
		Body:   strings.NewReader(string(payload)),
		Headers: k.headers(map[string]string{
			"Authorization": "Bearer " + key,
			"Content-Type":  "application/json",
			"Accept":        "application/json",
		}),
	})
	if len(raw) > 0 {
		if uerr := json.Unmarshal(raw, &resp); uerr != nil && err == nil {
			return nil, fmt.Errorf("decode summary from %s: %w", hostOf(endpoint), uerr)
		}
	}
	if len(resp.Errors) > 0 {
		return nil, errors.New("kagi summary: " + resp.Errors[0].Message)
	}
	if err != nil {
		return nil, err
	}
	if resp.Data == nil || strings.TrimSpace(resp.Data.Output) == "" {
		return nil, nil
	}
	a := &Answer{Text: CleanText(resp.Data.Output), Engine: k.name, Model: resp.Data.Engine}
	if target != "" {
		a.Sources = append(a.Sources, target)
	}
	return a, nil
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
		URL:     "https://api.search.brave.com/res/v1/summarizer/search?" + v.Encode(),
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
