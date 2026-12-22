package engine

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/heywoodlh/search-tui/internal/config"
)

// TestKagiSummarize checks the Summarizer API request: the best result is
// summarised and the answer comes back cleaned.
func TestKagiSummarize(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer secret-key" {
			t.Errorf("Authorization = %q", got)
		}
		raw, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("body is not JSON: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":{"output":"<b>Linus Torvalds</b> created Linux.","engine":"cecil"}}`)
	}))
	defer srv.Close()

	k := newKagiEngine(t, &config.Engine{APIKey: "secret-key"}, "", "")
	k.summarizeURL = srv.URL
	rs := []Result{
		{Title: "Linus Torvalds - Wikipedia", URL: "https://en.wikipedia.org/wiki/Linus_Torvalds"},
		{Title: "Other", URL: "https://other.example"},
	}
	ans, err := k.Summarize(context.Background(), Query{Text: "who is linus torvalds", Question: true}, rs)
	if err != nil {
		t.Fatal(err)
	}
	if ans == nil || !strings.Contains(ans.Text, "created Linux") {
		t.Fatalf("answer = %+v", ans)
	}
	if strings.Contains(ans.Text, "<b>") {
		t.Errorf("answer still has markup: %q", ans.Text)
	}
	if body["url"] != "https://en.wikipedia.org/wiki/Linus_Torvalds" {
		t.Errorf("summarised %v, want the first result", body["url"])
	}
	if ans.Engine != "kagi" || ans.Model != "cecil" {
		t.Errorf("engine/model = %q/%q", ans.Engine, ans.Model)
	}
	if len(ans.Sources) != 1 || ans.Sources[0] != "https://en.wikipedia.org/wiki/Linus_Torvalds" {
		t.Errorf("sources = %v", ans.Sources)
	}
}

// TestKagiSummarizeWithoutKeyIsSilent keeps a Session Link setup from failing:
// the API cannot summarise, so there is simply no answer.
func TestKagiSummarizeWithoutKeyIsSilent(t *testing.T) {
	k := newKagiEngine(t, &config.Engine{Token: "session-token"}, "", "")
	ans, err := k.Summarize(context.Background(), Query{Text: "q", Question: true}, nil)
	if err != nil || ans != nil {
		t.Fatalf("want silence, got %+v / %v", ans, err)
	}
}

// TestEnginesWithoutAISummary confirms the interface is opt-in: a plain engine
// does not claim to answer questions.
func TestEnginesWithoutAISummary(t *testing.T) {
	cfg, err := config.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	reg, err := NewRegistry(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"duckduckgo", "wikipedia", "nixpkgs"} {
		e, ok := reg.Get(name)
		if !ok {
			t.Fatalf("%s is not registered", name)
		}
		if _, ok := e.(AISummarizer); ok {
			t.Errorf("%s claims to have an AI summary", name)
		}
	}
	for _, name := range []string{"kagi", "brave"} {
		if _, ok := reg.Get(name); ok {
			t.Logf("%s is configured and summarises", name)
		}
	}
}
