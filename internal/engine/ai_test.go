package engine

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/heywoodlh/search-tui/internal/config"
)

// braveServer fakes the Answers endpoint and records the request it saw.
func braveServer(t *testing.T, body string, seen **http.Request, payload *map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = r
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, payload)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestBraveSummarize checks the Answers request shape and that the answer comes
// back as one string.
func TestBraveSummarize(t *testing.T) {
	var seen *http.Request
	var payload map[string]any
	srv := braveServer(t, `{"model":"brave","choices":[
		{"message":{"role":"assistant","content":"Linus Torvalds created Linux."},
		 "finish_reason":"stop"}]}`, &seen, &payload)

	cfg, err := config.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	b := &Brave{base: mk("brave", NewClient(cfg), &config.Engine{APIKey: "brave-key"}, KindWeb)}
	b.summarizeURL = srv.URL
	ans, err := b.Summarize(context.Background(), Query{Text: "who is linus torvalds", Question: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ans == nil || ans.Text != "Linus Torvalds created Linux." {
		t.Fatalf("answer = %+v", ans)
	}
	if ans.Engine != "brave" || ans.Kind != AnswerAI {
		t.Errorf("engine/kind = %q/%q", ans.Engine, ans.Kind)
	}
	// OpenAI-compatible: a POST with exactly one user message, not streamed.
	if seen == nil {
		t.Fatal("no request")
	}
	if seen.Method != http.MethodPost {
		t.Errorf("method = %s", seen.Method)
	}
	if got := seen.Header.Get("X-Subscription-Token"); got != "brave-key" {
		t.Errorf("X-Subscription-Token = %q", got)
	}
	if got, ok := payload["stream"]; !ok || got != false {
		t.Errorf("stream = %v, want false (the endpoint defaults to SSE)", got)
	}
	if payload["model"] != "brave" {
		t.Errorf("model = %v", payload["model"])
	}
	msgs, _ := payload["messages"].([]any)
	if len(msgs) != 1 {
		t.Fatalf("messages = %v", payload["messages"])
	}
	first, _ := msgs[0].(map[string]any)
	if first["role"] != "user" || first["content"] != "who is linus torvalds" {
		t.Errorf("message = %v", first)
	}
}

// TestSummarizeWithoutCredentialIsSilent keeps a question from failing when
// there is nothing to answer it with.
func TestSummarizeWithoutCredentialIsSilent(t *testing.T) {
	cfg, err := config.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	b := &Brave{base: mk("brave", NewClient(cfg), &config.Engine{}, KindWeb)}
	ans, err := b.Summarize(context.Background(), Query{Text: "q", Question: true}, nil)
	if err != nil || ans != nil {
		t.Fatalf("want silence, got %+v / %v", ans, err)
	}
}

// TestBraveSummaryReusesTheLoginCredential covers the wiring question: the key
// saved by ":login brave" (the auth file) is the key the Answers request
// authenticates with, with no second place to configure.
func TestBraveSummaryReusesTheLoginCredential(t *testing.T) {
	t.Setenv("SEARCH_TUI_AUTH", filepath.Join(t.TempDir(), "auth.json"))
	var seen *http.Request
	var payload map[string]any
	srv := braveServer(t, `{"model":"brave","choices":[{"message":{"content":"answered"}}]}`, &seen, &payload)

	a, err := config.LoadAuth()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Set("brave", config.AuthEntry{Method: "api_key", Values: map[string]string{"api_key": "from-login"}}); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	ec := cfg.EngineConfig("brave")
	b := &Brave{base: mk("brave", NewClient(cfg), ec, KindWeb)}
	b.summarizeURL = srv.URL
	ans, err := b.Summarize(context.Background(), Query{Text: "q", Question: true}, nil)
	if err != nil || ans == nil {
		t.Fatalf("answer = %+v / %v", ans, err)
	}
	if seen == nil || seen.Header.Get("X-Subscription-Token") != "from-login" {
		t.Errorf("the answer request did not use the :login credential")
	}
	// The search path reads the same value.
	if v, _ := ec.Secret(context.Background(), "api_key"); v != "from-login" {
		t.Errorf("search key = %q", v)
	}
}

// TestEnginesWithoutAISummary confirms the interface is opt-in: an engine
// without an answer API does not claim to answer questions.
func TestEnginesWithoutAISummary(t *testing.T) {
	cfg, err := config.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := NewRegistry(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"wikipedia", "nixpkgs", "nixpkgs:configuration", "kagi"} {
		e, ok := reg.Get(name)
		if !ok {
			continue // credential-gated engines are only registered when configured
		}
		if _, ok := e.(AISummarizer); ok {
			t.Errorf("%s claims to have an AI summary", name)
		}
	}
	// The engines that do answer: Brave's Answers API and DuckDuckGo's instant
	// answers, which a search can borrow through [summary] engine.
	for _, name := range []string{"brave", "duckduckgo"} {
		e, ok := reg.Get(name)
		if !ok {
			continue
		}
		if _, ok := e.(AISummarizer); !ok {
			t.Errorf("%s should answer questions", name)
		}
	}
}
