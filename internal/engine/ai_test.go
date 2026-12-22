package engine

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/heywoodlh/search-tui/internal/config"
)

// TestBraveSummarize checks the Summarizer API request and that the streamed
// answer is assembled into one answer.
func TestBraveSummarize(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Subscription-Token"); got != "brave-key" {
			t.Errorf("X-Subscription-Token = %q", got)
		}
		if got := r.URL.Query().Get("q"); got != "who is linus torvalds" {
			t.Errorf("q = %q", got)
		}
		if got := r.URL.Query().Get("summary"); got != "1" {
			t.Errorf("summary = %q, want 1", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"complete","title":"Linus Torvalds","summary":[
			{"type":"token","data":"Linus "},{"type":"token","data":"Torvalds created Linux."}]}`)
	}))
	defer srv.Close()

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
	if ans.Engine != "brave" || ans.Model != "Linus Torvalds" {
		t.Errorf("engine/model = %q/%q", ans.Engine, ans.Model)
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

// TestEnginesWithoutAISummary confirms the interface is opt-in: an engine
// without a summary endpoint does not claim to answer questions.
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
	// The engines that do answer: Brave's summariser and DuckDuckGo's instant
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
