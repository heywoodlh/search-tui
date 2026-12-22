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

func ddgEngine(t *testing.T) *DuckDuckGo {
	t.Helper()
	cfg, err := config.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	return &DuckDuckGo{base: mk("duckduckgo", NewClient(cfg), &config.Engine{}, KindWeb, KindImages)}
}

func bingEngine(t *testing.T) *Bing {
	t.Helper()
	cfg, err := config.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	return &Bing{base: mk("bing", NewClient(cfg), &config.Engine{}, KindWeb, KindImages)}
}

// TestDuckDuckGoImages checks the vqd handshake, the paging offset and the
// result shape (image, thumbnail, size and source page).
func TestDuckDuckGoImages(t *testing.T) {
	var ijsQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/search":
			_, _ = io.WriteString(w, `<html><script>DDG.deep = {vqd: "4-123456"};</script></html>`)
		case "/i.js":
			ijsQuery = r.URL.RawQuery
			if got := r.Header.Get("Referer"); got != "https://duckduckgo.com/" {
				t.Errorf("Referer = %q", got)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"results":[
				{"title":"Red panda","image":"https://img.example/panda.jpg","thumbnail":"https://img.example/panda_t.jpg",
				 "url":"https://page.example/panda","width":1600,"height":1067,"source":"Bing"},
				{"title":"No image","url":"https://page.example/x"}]}`)
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	d := ddgEngine(t)
	d.vqdURL = srv.URL + "/search"
	d.imageURL = srv.URL + "/i.js"
	rs, err := d.Search(context.Background(), Query{Text: "red panda", Kind: KindImages, Limit: 10, Page: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 {
		t.Fatalf("want 1 result (the one without an image is skipped), got %d", len(rs))
	}
	if !strings.Contains(ijsQuery, "vqd=4-123456") {
		t.Errorf("image request lost the vqd token: %q", ijsQuery)
	}
	if !strings.Contains(ijsQuery, "s=10") {
		t.Errorf("page 2 should offset by the limit: %q", ijsQuery)
	}
	r := rs[0]
	if r.URL != "https://img.example/panda.jpg" {
		t.Errorf("url = %q, want the image itself", r.URL)
	}
	if r.Image == nil || r.Image.Thumb != "https://img.example/panda_t.jpg" || r.Image.Source != "https://page.example/panda" {
		t.Errorf("image = %+v", r.Image)
	}
	if r.Image.Width != 1600 || r.Image.Height != 1067 || r.Image.Format != "jpeg" {
		t.Errorf("image size/format = %+v", r.Image)
	}
	if r.Meta != "1600×1067 · jpeg · page.example · bing" {
		t.Errorf("meta = %q", r.Meta)
	}
	var page string
	for _, d := range r.Details {
		if d.Label == "page" {
			page = d.Value
		}
	}
	if page != "https://page.example/panda" {
		t.Errorf("page detail = %q", page)
	}
}

// TestBingImages parses the JSON payload Bing embeds in each iusc anchor.
func TestBingImages(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("first"); got != "11" {
			t.Errorf("first = %q, want the page offset", got)
		}
		_, _ = io.WriteString(w, `<a class="iusc" style="x" m="{&quot;murl&quot;:&quot;https://img.example/a.png&quot;,&quot;turl&quot;:&quot;https://thumb.example/a.jpg&quot;,&quot;purl&quot;:&quot;https://page.example/a&quot;,&quot;t&quot;:&quot;A &amp;amp; B&quot;}"></a>
			<a class="iusc" m="{&quot;t&quot;:&quot;no media&quot;}"></a>`)
	}))
	defer srv.Close()

	b := bingEngine(t)
	b.imagesURL = srv.URL + "/images/async"
	rs, err := b.Search(context.Background(), Query{Text: "x", Kind: KindImages, Limit: 10, Page: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 1 {
		t.Fatalf("want 1 result, got %d: %+v", len(rs), rs)
	}
	r := rs[0]
	if r.Title != "A & B" {
		t.Errorf("title = %q (entities should be decoded once)", r.Title)
	}
	if r.Image.Full != "https://img.example/a.png" || r.Image.Thumb != "https://thumb.example/a.jpg" {
		t.Errorf("image = %+v", r.Image)
	}
	if r.Image.Format != "png" {
		t.Errorf("format = %q", r.Image.Format)
	}
}

// TestImageKindUnsupportedByDefault keeps a plain web engine out of images.
func TestImageKindUnsupportedByDefault(t *testing.T) {
	cfg, err := config.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DefaultEngine = "wikipedia"
	reg, err := NewRegistry(cfg)
	if err != nil {
		t.Fatal(err)
	}
	e, ok := reg.ImagesEngine("wikipedia")
	if !ok {
		t.Fatal("no image engine found")
	}
	if e.Name() == "wikipedia" {
		t.Errorf("images should not use an engine that cannot search them")
	}
	if !e.Supports(KindImages) {
		t.Errorf("%s does not support images", e.Name())
	}
	// A paid engine that needs credentials of its own is not picked for the
	// quick image switch either.
	if e.Name() == "kagi" {
		t.Errorf("images picked a credential-gated engine")
	}
}

// TestResolveKindsRouteToTheirEngine checks that asking for a nix kind with a
// web engine configured still reaches the nix engine.
func TestResolveKindsRouteToTheirEngine(t *testing.T) {
	cfg, err := config.Parse("")
	if err != nil {
		t.Fatal(err)
	}
	cfg.DefaultEngine = "duckduckgo"
	reg, err := NewRegistry(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for kind, want := range map[Kind]string{KindPackages: "nixpkgs", KindOptions: "nixopts"} {
		e, k, err := reg.Resolve("", kind)
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if e.Name() != want || k != kind {
			t.Errorf("Resolve(%q) = %s/%s, want %s/%s", kind, e.Name(), k, want, kind)
		}
	}
	e, _, err := reg.Resolve("duckduckgo", KindPackages)
	if err != nil {
		t.Fatal(err)
	}
	if e.Name() != "nixpkgs" {
		t.Errorf("a web engine asked for packages should fall through to nixpkgs, got %s", e.Name())
	}
}
