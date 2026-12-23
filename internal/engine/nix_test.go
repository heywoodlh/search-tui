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

// newNixServer serves the alias listing and one channel's search endpoint, and
// records the requests it receives.
type nixServer struct {
	*httptest.Server
	searches []map[string]any
	indexes  []string
	aliases  string
	response string
}

func newNixServer(t *testing.T) *nixServer {
	t.Helper()
	n := &nixServer{
		aliases: "latest-51-nixos-unstable\nlatest-54-nixos-unstable\nlatest-53-nixos-26.11\nlatest-54-images\n",
	}
	n.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/_cat/aliases"):
			if got := r.Header.Get("Authorization"); !strings.HasPrefix(got, "Basic ") {
				t.Errorf("alias listing without basic auth: %q", got)
			}
			_, _ = io.WriteString(w, n.aliases)
		case strings.HasSuffix(r.URL.Path, "/_search"):
			if got := r.Header.Get("Authorization"); !strings.HasPrefix(got, "Basic ") {
				t.Errorf("search without basic auth: %q", got)
			}
			body, _ := io.ReadAll(r.Body)
			var q map[string]any
			if err := json.Unmarshal(body, &q); err != nil {
				t.Errorf("search body is not JSON: %v (%s)", err, body)
			}
			n.searches = append(n.searches, q)
			n.indexes = append(n.indexes, strings.TrimPrefix(strings.TrimSuffix(r.URL.Path, "/_search"), "/"))
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, n.response)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(n.Close)
	return n
}

func nixEngine(t *testing.T, kind Kind) *base {
	t.Helper()
	cfg, err := config.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	return &base{name: string(kind), client: NewClient(cfg), cfg: &config.Engine{}}
}

// TestNixPackages checks the query, the index discovery and the inline details.
func TestNixPackages(t *testing.T) {
	srv := newNixServer(t)
	srv.response = `{"hits":{"total":{"value":1},"hits":[{"_source":{
		"type":"package","package_attr_name":"ripgrep","package_pname":"ripgrep","package_pversion":"16.0.0",
		"package_description":"Utility that combines the usability of The Silver Searcher with the raw speed of grep",
		"package_homepage":["https://github.com/BurntSushi/ripgrep"],
		"package_license_set":["Unlicense","MIT"],
		"package_maintainers":[{"name":"Robin Gloster","github":"globin"}],
		"package_programs":["rg"],"package_outputs":["out"],
		"package_platforms":["x86_64-linux","aarch64-darwin","i686-cygwin","wasm64-wasip1"],
		"package_position":"pkgs/by-name/ri/ripgrep/package.nix:68"}}]}}`
	p := &NixPackages{base: *nixEngine(t, KindPackages)}
	p.idx.backend = srv.URL
	rs, err := p.Search(context.Background(), Query{Text: "ripgrep", Kind: KindPackages, Limit: 5, Page: 2, Channel: "unstable"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 {
		t.Fatalf("want 1 result, got %d", len(rs))
	}
	// The newest alias wins, so a nixos-search schema bump does not break it.
	if srv.indexes[0] != "latest-54-nixos-unstable" {
		t.Errorf("index = %q, want the newest schema alias", srv.indexes[0])
	}
	q := srv.searches[0]
	if q["from"] != float64(5) || q["size"] != float64(5) {
		t.Errorf("paging: from=%v size=%v, want from 5 size 5", q["from"], q["size"])
	}
	body, _ := json.Marshal(q)
	if !strings.Contains(string(body), `"type":"package"`) {
		t.Errorf("query does not filter on package type: %s", body)
	}
	r := rs[0]
	if r.Title != "ripgrep" || r.Snippet == "" || !strings.Contains(r.URL, "channel=unstable") {
		t.Errorf("result = %+v", r)
	}
	if r.Meta != "16.0.0 · Unlicense, MIT" {
		t.Errorf("meta = %q", r.Meta)
	}
	got := map[string]string{}
	for _, d := range r.Details {
		got[d.Label] = d.Value
	}
	for label, want := range map[string]string{
		"version":     "16.0.0",
		"license":     "Unlicense, MIT",
		"homepage":    "https://github.com/BurntSushi/ripgrep",
		"platforms":   "aarch64-darwin, x86_64-linux", // only linux/darwin, no cygwin/wasm
		"programs":    "rg",
		"maintainers": "@globin",
		"position":    "pkgs/by-name/ri/ripgrep/package.nix:68",
	} {
		if got[label] != want {
			t.Errorf("detail %q = %q, want %q", label, got[label], want)
		}
	}
	if !strings.Contains(got["install"], "nix shell nixpkgs#ripgrep") {
		t.Errorf("install detail = %q", got["install"])
	}
}

// TestNixOptions checks the option source filter and the rendered description.
func TestNixOptions(t *testing.T) {
	srv := newNixServer(t)
	srv.response = `{"hits":{"hits":[{"_source":{
		"type":"home-manager-option","option_name":"programs.git.enable","option_type":"boolean",
		"option_default":"false","option_example":"true",
		"option_description":"<rendered-html><p>Whether to enable Git.</p></rendered-html>",
		"option_source":"modules/programs/git.nix"}}]}}`
	o := &NixOptions{base: *nixEngine(t, KindOptions)}
	o.idx.backend = srv.URL
	rs, err := o.Search(context.Background(), Query{Text: "git enable", Kind: KindOptions, Limit: 10, Page: 1, Channel: "26.11", Source: "home-manager"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 {
		t.Fatalf("want 1 result, got %d", len(rs))
	}
	body, _ := json.Marshal(srv.searches[0])
	if !strings.Contains(string(body), `"type":"home-manager-option"`) {
		t.Errorf("query does not filter on the option source: %s", body)
	}
	if srv.indexes[0] != "latest-54-nixos-26.11" {
		t.Errorf("index = %q", srv.indexes[0])
	}
	r := rs[0]
	if r.Title != "programs.git.enable" {
		t.Errorf("title = %q", r.Title)
	}
	if strings.Contains(r.Snippet, "<p>") || r.Snippet != "Whether to enable Git." {
		t.Errorf("description not cleaned: %q", r.Snippet)
	}
	if !strings.Contains(r.URL, "source=home-manager") {
		t.Errorf("url = %q", r.URL)
	}
	var declared string
	for _, d := range r.Details {
		if d.Label == "declared in" {
			declared = d.Value
		}
	}
	if declared != "modules/programs/git.nix" {
		t.Errorf("declared in = %q", declared)
	}
}

// TestNixChannelAndSourceValidation keeps bad values out of the index URL.
func TestNixChannelAndSourceValidation(t *testing.T) {
	p := &NixPackages{base: *nixEngine(t, KindPackages)}
	p.idx.backend = "http://127.0.0.1:1"
	if _, err := p.Search(context.Background(), Query{Text: "x", Kind: KindPackages, Channel: "nixos-../../etc"}); err == nil {
		t.Error("unknown channel should be rejected before the request")
	}
	o := &NixOptions{base: *nixEngine(t, KindOptions)}
	o.idx.backend = "http://127.0.0.1:1"
	if _, err := o.Search(context.Background(), Query{Text: "x", Kind: KindOptions, Source: "guix"}); err == nil {
		t.Error("unknown source should be rejected before the request")
	}
	if _, err := NormalizeChannel(""); err != nil {
		t.Errorf("empty channel should default: %v", err)
	}
	if _, err := NormalizeSource("home_manager"); err != nil {
		t.Errorf("underscored source should be accepted: %v", err)
	}
}

// TestNixBackendErrorIsReported keeps a broken backend from looking like an
// empty result set.
func TestNixBackendErrorIsReported(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "nope", http.StatusBadGateway)
	}))
	defer srv.Close()
	p := &NixPackages{base: *nixEngine(t, KindPackages)}
	p.idx.backend = srv.URL
	_, err := p.Search(context.Background(), Query{Text: "x", Kind: KindPackages})
	if err == nil || !strings.Contains(err.Error(), "search.nixos.org") {
		t.Fatalf("want a backend error, got %v", err)
	}
}
