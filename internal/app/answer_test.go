package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/heywoodlh/search-tui/internal/config"
	"github.com/heywoodlh/search-tui/internal/engine"
)

// TestPlanQuestion checks that a trailing "?" asks for an AI summary and is
// not part of the query the engine receives.
func TestPlanQuestion(t *testing.T) {
	a := testApp(t)
	p, err := a.Plan("who is heywoodlh ?", PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !p.Query.Question {
		t.Error("Question should be set for a query ending in ?")
	}
	if p.Query.Text != "who is heywoodlh" {
		t.Errorf("query text = %q, want the question without the mark", p.Query.Text)
	}
	// A question mark inside the query is not a request for a summary.
	p, err = a.Plan("what is a ? wildcard", PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Query.Question {
		t.Error("Question should only be set by a trailing ?")
	}
}

// TestAnswerUsesSummaryCommand checks the LLM fallback: an engine without an
// AI summary still answers when a summariser command is configured.
func TestAnswerUsesSummaryCommand(t *testing.T) {
	a := testApp(t)
	dir := t.TempDir()
	script := filepath.Join(dir, "summarise.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat >/dev/null\necho 'a short answer'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	a.Cfg.Summary.Command = script
	p, err := a.Plan("who is heywoodlh ?", PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rs := []engine.Result{{Title: "A", URL: "https://a.example", Snippet: "snippet"}}
	ans := a.Answer(context.Background(), &p, rs)
	if ans == nil || ans.Text != "a short answer" {
		t.Fatalf("answer = %+v", ans)
	}
	if len(ans.Sources) != 1 || ans.Sources[0] != "https://a.example" {
		t.Errorf("sources = %v", ans.Sources)
	}
	// Without a command and without an engine summary the request fails
	// silently: no answer, no error.
	a.Cfg.Summary.Command = ""
	if got := a.Answer(context.Background(), &p, rs); got != nil {
		t.Errorf("answer without a summariser = %+v, want nil", got)
	}
	// A query that did not ask a question never gets a summary.
	p.Query.Question = false
	a.Cfg.Summary.Command = script
	if got := a.Answer(context.Background(), &p, rs); got != nil {
		t.Errorf("answer for a non-question = %+v, want nil", got)
	}
}

// TestSearchRecordsFallbackEngine checks that paging can retry the engine the
// user asked for after a fallback produced the results.
func TestSearchRecordsFallbackEngine(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":{"items":[{"name":"Fallback hit","link":"https://fallback.example","description":"d"}]}}`)
	}))
	defer good.Close()

	cfg, err := config.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DefaultEngine = "broken"
	cfg.FallbackEngine = "fallback"
	cfg.Engines["broken"] = &config.Engine{Type: "json", URL: bad.URL + "/?q={query}", ResultsPath: "data.items", TitleField: "name", URLField: "link"}
	cfg.Engines["fallback"] = &config.Engine{Type: "json", URL: good.URL + "/?q={query}", ResultsPath: "data.items", TitleField: "name", URLField: "link"}
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.Plan("anything", PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	rs, err := a.Search(context.Background(), &p)
	if err != nil {
		t.Fatalf("search should fall back, got %v", err)
	}
	if len(rs) != 1 || rs[0].Title != "Fallback hit" {
		t.Fatalf("results = %+v", rs)
	}
	if p.Engine.Name() != "fallback" {
		t.Errorf("engine = %s, want fallback", p.Engine.Name())
	}
	if p.FallbackFrom != "broken" {
		t.Errorf("FallbackFrom = %q, want the engine the user asked for", p.FallbackFrom)
	}
	if !strings.Contains(p.Notice, "broken failed") {
		t.Errorf("notice = %q", p.Notice)
	}
}

// testApp builds an app with the default configuration.
func testApp(t *testing.T) *App {
	t.Helper()
	cfg, err := config.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DefaultEngine = "duckduckgo"
	a, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
