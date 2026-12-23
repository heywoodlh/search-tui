package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// AI summaries. A query that ends in "?" asks for an answer to the question,
// shown above the results the way Kagi's search page renders one. An engine
// that can answer implements AISummarizer (Brave's Answers API and
// DuckDuckGo's instant answers do); a configured summary.command answers for
// any engine, and when none of them can the results are shown alone.

// Answer kinds: an AI-generated summary, or a structured instant answer that
// an engine looks up (DuckDuckGo's abstracts, for example).
const (
	AnswerAI      = "ai"
	AnswerInstant = "instant"
)

// Answer is an engine's answer to a question.
type Answer struct {
	// Text is the summary, in Markdown-ish plain text.
	Text string
	// Kind is AnswerAI or AnswerInstant; empty means an AI summary.
	Kind string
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

// braveAnswersAPI is Brave's OpenAI-compatible Answers endpoint. It replaced
// the Summarizer endpoint, which their API no longer documents.
const braveAnswersAPI = "https://api.search.brave.com/res/v1/chat/completions"

// Summarize asks Brave's Answers API for a cited answer. It needs an API key
// from the Answers plan; without one this returns nothing and the caller falls
// back to a local summary.command or to the results alone.
func (b *Brave) Summarize(ctx context.Context, q Query, _ []Result) (*Answer, error) {
	key, err := b.cfg.Secret(ctx, "api_key")
	if err != nil {
		return nil, err
	}
	if key == "" || strings.TrimSpace(q.Text) == "" {
		return nil, nil
	}
	payload, err := json.Marshal(map[string]any{
		"messages": []map[string]string{{"role": "user", "content": q.Text}},
		"model":    "brave",
		// The endpoint streams server-sent events unless this is false.
		"stream": false,
	})
	if err != nil {
		return nil, err
	}
	endpoint := b.summarizeURL
	if endpoint == "" {
		endpoint = braveAnswersAPI
	}
	body, _, err := b.client.Do(ctx, Request{
		Method: http.MethodPost,
		URL:    endpoint,
		Body:   bytes.NewReader(payload),
		Headers: b.headers(map[string]string{
			"X-Subscription-Token": key,
			"Content-Type":         "application/json",
			"Accept":               "application/json",
		}),
	})
	if err != nil {
		return nil, err
	}
	var resp struct {
		Model   string `json:"model"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
			Delta struct {
				Content string `json:"content"`
			} `json:"delta"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Error *struct {
			Detail string `json:"detail"`
			Code   string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("decode brave answer: %w", err)
	}
	if resp.Error != nil && resp.Error.Detail != "" {
		return nil, fmt.Errorf("brave answers: %s", resp.Error.Detail)
	}
	var sb strings.Builder
	for _, c := range resp.Choices {
		sb.WriteString(c.Message.Content)
		sb.WriteString(c.Delta.Content) // the streaming shape, in case
	}
	text := strings.TrimSpace(sb.String())
	if text == "" {
		return nil, nil
	}
	ans := &Answer{Text: CleanText(text), Engine: b.name, Kind: AnswerAI}
	if resp.Model != "" {
		ans.Model = resp.Model
	}
	return ans, nil
}

// ------------------------------------------------------------- DuckDuckGo

// ddgInstantAPI is the Instant Answer endpoint, which answers entity questions
// (an abstract, a definition, a calculation) without a key.
const ddgInstantAPI = "https://api.duckduckgo.com/"

// Summarize answers from DuckDuckGo's Instant Answer API. It is an instant
// answer rather than a generated summary, so the answer is labelled as such;
// for questions with no instant answer it returns nothing and the caller
// moves on (a local summary.command, or results alone).
func (d *DuckDuckGo) Summarize(ctx context.Context, q Query, _ []Result) (*Answer, error) {
	if strings.TrimSpace(q.Text) == "" {
		return nil, nil
	}
	endpoint := d.iaURL
	if endpoint == "" {
		endpoint = ddgInstantAPI
	}
	v := url.Values{
		"q":             {q.Text},
		"format":        {"json"},
		"no_html":       {"1"},
		"skip_disambig": {"1"},
		"t":             {"search-tui"},
	}
	var resp struct {
		AbstractText  string `json:"AbstractText"`
		AbstractURL   string `json:"AbstractURL"`
		Answer        string `json:"Answer"`
		Definition    string `json:"Definition"`
		DefinitionURL string `json:"DefinitionURL"`
	}
	if err := d.client.JSON(ctx, Request{URL: endpoint + "?" + v.Encode(), Headers: d.headers(nil)}, &resp); err != nil {
		return nil, err
	}
	text := ""
	for _, cand := range []string{resp.AbstractText, resp.Answer, resp.Definition} {
		if strings.TrimSpace(cand) != "" {
			text = cand
			break
		}
	}
	if text == "" {
		return nil, nil
	}
	ans := &Answer{Text: CleanText(text), Engine: d.name, Kind: AnswerInstant}
	for _, u := range []string{resp.AbstractURL, resp.DefinitionURL} {
		if u != "" && strings.HasPrefix(u, "http") {
			ans.Sources = append(ans.Sources, u)
			break
		}
	}
	return ans, nil
}
