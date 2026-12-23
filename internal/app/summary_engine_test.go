package app

import (
	"context"
	"strings"
	"testing"

	"github.com/heywoodlh/search-tui/internal/config"
	"github.com/heywoodlh/search-tui/internal/engine"
)

// stubSummarizer stands in for an engine that can answer a question.
type stubSummarizer struct {
	name  string
	text  string
	kinds []engine.Kind
	// gotQuestion records the query the app sent.
	gotQuestion engine.Query
}

func (s *stubSummarizer) Name() string         { return s.name }
func (s *stubSummarizer) Kinds() []engine.Kind { return s.kinds }
func (s *stubSummarizer) Search(context.Context, engine.Query) ([]engine.Result, error) {
	return nil, nil
}
func (s *stubSummarizer) SearchURL(q engine.Query) string { return "https://example.invalid/" + q.Text }
func (s *stubSummarizer) Supports(k engine.Kind) bool {
	for _, have := range s.kinds {
		if have == k {
			return true
		}
	}
	return false
}
func (s *stubSummarizer) Summarize(_ context.Context, q engine.Query, _ []engine.Result) (*engine.Answer, error) {
	s.gotQuestion = q
	return &engine.Answer{Text: s.text, Engine: s.name}, nil
}

// TestAnswerUsesConfiguredSummaryEngine checks the overlay the user asked for:
// searching with an engine that cannot summarise shows the summary engine's
// answer above that engine's own results.
func TestAnswerUsesConfiguredSummaryEngine(t *testing.T) {
	a := newApp(t, "default_engine = \"duckduckgo\"\n[summary]\nengine = \"answerer\"\n")
	stub := &stubSummarizer{name: "answerer", text: "Linux is a kernel.", kinds: []engine.Kind{engine.KindWeb}}
	a.Reg.Set("answerer", stub)

	plan, err := a.Plan("what is linux ?", PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	results := []engine.Result{{Title: "Linux", URL: "https://example.org/linux"}}
	ans := a.Answer(context.Background(), &plan, results)
	if ans == nil {
		t.Fatal("no answer")
	}
	if ans.Text != "Linux is a kernel." {
		t.Errorf("text = %q", ans.Text)
	}
	if ans.Engine != "answerer" {
		t.Errorf("engine = %q, want the summary engine", ans.Engine)
	}
	// The question reaches the summary engine without the trailing "?".
	if strings.HasSuffix(stub.gotQuestion.Text, "?") || stub.gotQuestion.Text != "what is linux" {
		t.Errorf("question = %q", stub.gotQuestion.Text)
	}
	if !stub.gotQuestion.Question {
		t.Error("the summariser should see a question")
	}
	// The search engine is unchanged: results still come from it.
	if plan.Engine == nil || plan.Engine.Name() != "duckduckgo" {
		t.Errorf("search engine = %v", plan.Engine)
	}
}

// TestAnswerFallsBackToTheSearchEngineWithoutConfig keeps the old behaviour.
func TestAnswerFallsBackToTheSearchEngineWithoutConfig(t *testing.T) {
	a := newApp(t, "default_engine = \"duckduckgo\"\n")
	stub := &stubSummarizer{name: "duckduckgo", text: "instant answer", kinds: []engine.Kind{engine.KindWeb}}
	a.Reg.Set("duckduckgo", stub)

	plan, err := a.Plan("who is linus torvalds ?", PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ans := a.Answer(context.Background(), &plan, nil)
	if ans == nil || ans.Text != "instant answer" {
		t.Fatalf("answer = %+v", ans)
	}
}

// TestAnswerIgnoresAnUnavailableSummaryEngine falls through when the configured
// engine is not registered (no credentials, typo) instead of failing.
func TestAnswerIgnoresAnUnavailableSummaryEngine(t *testing.T) {
	a := newApp(t, "default_engine = \"duckduckgo\"\n[summary]\nengine = \"brave\"\n")
	stub := &stubSummarizer{name: "duckduckgo", text: "native", kinds: []engine.Kind{engine.KindWeb}}
	a.Reg.Set("duckduckgo", stub)

	plan, err := a.Plan("what is linux ?", PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ans := a.Answer(context.Background(), &plan, nil)
	if ans == nil || ans.Text != "native" {
		t.Fatalf("a missing summary engine should fall through, got %+v", ans)
	}
}

// TestAnswerIgnoresANonSummarizerEngine skips a configured engine that has no
// summary support rather than returning nothing.
func TestAnswerIgnoresANonSummarizerEngine(t *testing.T) {
	a := newApp(t, "default_engine = \"duckduckgo\"\n[summary]\nengine = \"plain\"\n")
	a.Reg.Set("plain", &plainEngine{name: "plain"})
	stub := &stubSummarizer{name: "duckduckgo", text: "native", kinds: []engine.Kind{engine.KindWeb}}
	a.Reg.Set("duckduckgo", stub)

	plan, err := a.Plan("what is linux ?", PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ans := a.Answer(context.Background(), &plan, nil)
	if ans == nil || ans.Text != "native" {
		t.Fatalf("got %+v", ans)
	}
}

// plainEngine is an engine without summary support.
type plainEngine struct{ name string }

func (p *plainEngine) Name() string         { return p.name }
func (p *plainEngine) Kinds() []engine.Kind { return []engine.Kind{engine.KindWeb} }
func (p *plainEngine) Search(context.Context, engine.Query) ([]engine.Result, error) {
	return nil, nil
}
func (p *plainEngine) SearchURL(engine.Query) string { return "" }
func (p *plainEngine) Supports(k engine.Kind) bool   { return k == engine.KindWeb }

// TestSummaryEngineConfigIsParsed covers the new key.
func TestSummaryEngineConfigIsParsed(t *testing.T) {
	cfg, err := config.Parse("[summary]\nengine = \"brave\"\ncommand = \"ollama run llama3.2:1b\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Summary.Engine != "brave" {
		t.Errorf("engine = %q", cfg.Summary.Engine)
	}
	if cfg.Summary.Command == "" {
		t.Error("the command should still parse")
	}
}
