package engine

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/heywoodlh/search-tui/internal/config"
)

func ddgWithIA(t *testing.T, body string, status int) *DuckDuckGo {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("q"); got == "" {
			t.Errorf("q missing")
		}
		if got := r.URL.Query().Get("format"); got != "json" {
			t.Errorf("format = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	cfg, err := config.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	return &DuckDuckGo{base: mk("duckduckgo", NewClient(cfg), &config.Engine{}, KindWeb, KindImages), iaURL: srv.URL}
}

// TestDuckDuckGoInstantAnswer checks the abstract is used as an answer, with
// its source, and that it is labelled as an instant answer.
func TestDuckDuckGoInstantAnswer(t *testing.T) {
	d := ddgWithIA(t, `{"AbstractText":"Linux is a family of Unix-like operating systems.",
		"AbstractURL":"https://en.wikipedia.org/wiki/Linux","AbstractSource":"Wikipedia",
		"Heading":"Linux","Type":"A"}`, http.StatusOK)
	ans, err := d.Summarize(context.Background(), Query{Text: "what is linux", Question: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ans == nil || !strings.Contains(ans.Text, "Unix-like") {
		t.Fatalf("answer = %+v", ans)
	}
	if ans.Kind != AnswerInstant {
		t.Errorf("kind = %q, want %q", ans.Kind, AnswerInstant)
	}
	if ans.Engine != "duckduckgo" {
		t.Errorf("engine = %q", ans.Engine)
	}
	if len(ans.Sources) != 1 || ans.Sources[0] != "https://en.wikipedia.org/wiki/Linux" {
		t.Errorf("sources = %v", ans.Sources)
	}
}

// TestDuckDuckGoNoInstantAnswerIsSilent keeps a question from failing when the
// API has nothing for it.
func TestDuckDuckGoNoInstantAnswerIsSilent(t *testing.T) {
	d := ddgWithIA(t, `{"Type":"","AbstractText":"","Answer":""}`, http.StatusOK)
	ans, err := d.Summarize(context.Background(), Query{Text: "what is a variadic function", Question: true}, nil)
	if err != nil || ans != nil {
		t.Fatalf("want silence, got %+v / %v", ans, err)
	}
}

// TestDuckDuckGoAnswerField covers questions that come back as a computed
// answer rather than an abstract.
func TestDuckDuckGoAnswerField(t *testing.T) {
	d := ddgWithIA(t, `{"Answer":"42","AnswerType":"calc","Type":"E"}`, http.StatusOK)
	ans, err := d.Summarize(context.Background(), Query{Text: "6*7", Question: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ans == nil || ans.Text != "42" {
		t.Fatalf("answer = %+v", ans)
	}
}
