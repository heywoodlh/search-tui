package engine

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// The nix searches read the same Elasticsearch cluster that
// https://search.nixos.org queries. The site is JavaScript-only, so the TUI
// talks to the index directly and reproduces the parts of the site's UX that
// matter in a terminal: the package/option details, channel switching and the
// option source (NixOS, Home Manager, nix-darwin).
//
// One index holds every channel and every document type (package, option,
// home-manager-option, darwin-option); the queries filter on `type` and pick
// the index by channel.

const (
	// nixBackend is the site's Elasticsearch proxy.
	nixBackend = "https://search.nixos.org/backend"
	// nixUser and nixPass are the credentials the public front end ships in
	// its own JavaScript bundle: the proxy authenticates the site, not the
	// visitor, so they are not secrets.
	nixUser = "aWVSALXpZv"
	nixPass = "X8gPHnzL52wFEekuxsfQ9cSh" //nolint:gosec // G101: a public front-end credential, published by the site itself
	// nixSchemaFallback is the mapping schema the index alias carried when
	// this code was written; it is only used when alias discovery fails.
	nixSchemaFallback = 53
)

// NixChannels lists the channels search.nixos.org offers, newest first.
var NixChannels = []string{"unstable", "26.11", "26.05"}

// NixSources lists the option sources, in the order the site presents them.
var NixSources = []string{"nixos", "home-manager", "nix-darwin"}

// nixOptionType maps a source to the `type` its documents carry.
func nixOptionType(source string) (string, bool) {
	switch source {
	case "", "nixos":
		return "option", true
	case "home-manager":
		return "home-manager-option", true
	case "nix-darwin":
		return "darwin-option", true
	}
	return "", false
}

// NormalizeChannel validates a channel name.
func NormalizeChannel(c string) (string, error) {
	c = strings.ToLower(strings.TrimSpace(c))
	if c == "" {
		return NixChannels[0], nil
	}
	for _, n := range NixChannels {
		if n == c {
			return c, nil
		}
	}
	return "", fmt.Errorf("unknown channel %q (want %s)", c, strings.Join(NixChannels, ", "))
}

// NormalizeSource validates an option source.
func NormalizeSource(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return NixSources[0], nil
	}
	s = strings.ReplaceAll(s, "_", "-")
	for _, n := range NixSources {
		if n == s {
			return s, nil
		}
	}
	return "", fmt.Errorf("unknown source %q (want %s)", s, strings.Join(NixSources, ", "))
}

// nixIndexer resolves the per-channel index alias and caches the schema
// version it discovers, so a nixos-search upgrade does not break the search.
type nixIndexer struct {
	mu     sync.Mutex
	schema int
	// backend overrides the API root in tests.
	backend string
}

func (n *nixIndexer) root() string {
	if n.backend != "" {
		return n.backend
	}
	return nixBackend
}

// schemaVersion returns the newest mapping schema the aliases mention.
func (n *nixIndexer) schemaVersion(ctx context.Context, c *Client) int {
	n.mu.Lock()
	schema := n.schema
	n.mu.Unlock()
	if schema > 0 {
		return schema
	}
	schema = nixSchemaFallback
	body, _, err := c.Do(ctx, Request{URL: n.root() + "/_cat/aliases?h=alias", Headers: nixAuth()})
	if err == nil {
		for _, line := range strings.Split(string(body), "\n") {
			rest, ok := strings.CutPrefix(strings.TrimSpace(line), "latest-")
			if !ok {
				continue
			}
			ver, tail, ok := strings.Cut(rest, "-")
			if !ok || !strings.HasPrefix(tail, "nixos-") {
				continue
			}
			if v, err := strconv.Atoi(ver); err == nil && v > schema {
				schema = v
			}
		}
	}
	n.mu.Lock()
	n.schema = schema
	n.mu.Unlock()
	return schema
}

// index returns the search index for channel.
func (n *nixIndexer) index(ctx context.Context, c *Client, channel string) string {
	return fmt.Sprintf("latest-%d-nixos-%s", n.schemaVersion(ctx, c), channel)
}

func nixAuth() map[string]string {
	return map[string]string{
		"Authorization": "Basic " + basicAuth(nixUser, nixPass),
		"Content-Type":  "application/json",
	}
}

// basicAuth encodes credentials for the Authorization header.
func basicAuth(user, pass string) string {
	return base64.StdEncoding.EncodeToString([]byte(user + ":" + pass))
}

// ------------------------------------------------------------- packages

// NixPackages searches nixpkgs through search.nixos.org.
type NixPackages struct {
	base
	idx nixIndexer
}

func (p *NixPackages) SearchURL(q Query) string {
	ch, _ := NormalizeChannel(q.Channel)
	return fmt.Sprintf("https://search.nixos.org/packages?channel=%s&query=%s", url.QueryEscape(ch), url.QueryEscape(q.Text))
}

func (p *NixPackages) Search(ctx context.Context, q Query) ([]Result, error) {
	if q.Kind != KindPackages {
		return nil, fmt.Errorf("nixpkgs searches packages, not %s", q.Kind)
	}
	ch, err := NormalizeChannel(q.Channel)
	if err != nil {
		return nil, err
	}
	limit := limitOf(q, 10)
	body, _, err := p.client.Do(ctx, Request{
		Method:  http.MethodPost,
		URL:     p.idx.root() + "/" + p.idx.index(ctx, p.client, ch) + "/_search",
		Body:    strings.NewReader(string(mustJSON(nixQuery(q.Text, "package", limit, pageOf(q))))),
		Headers: nixAuth(),
	})
	if err != nil {
		return nil, fmt.Errorf("search.nixos.org: %w", err)
	}
	var resp struct {
		Hits struct {
			Hits []struct {
				Source nixPackage `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
		Error any `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("search.nixos.org: %w", err)
	}
	if resp.Error != nil && len(resp.Hits.Hits) == 0 {
		return nil, fmt.Errorf("search.nixos.org rejected the query: %v", resp.Error)
	}
	rs := make([]Result, 0, len(resp.Hits.Hits))
	for _, h := range resp.Hits.Hits {
		rs = append(rs, h.Source.result(ch))
	}
	if len(rs) == 0 {
		return nil, fmt.Errorf("no packages match %q in channel %s", q.Text, ch)
	}
	return rs, nil
}

// nixPackage is the subset of a package document the TUI shows.
type nixPackage struct {
	Type        string   `json:"type"`
	AttrName    string   `json:"package_attr_name"`
	Pname       string   `json:"package_pname"`
	Pversion    string   `json:"package_pversion"`
	Description string   `json:"package_description"`
	LongDesc    string   `json:"package_longDescription"`
	Homepage    []string `json:"package_homepage"`
	LicenseSet  []string `json:"package_license_set"`
	Maintainers []struct {
		Name   string `json:"name"`
		Github string `json:"github"`
	} `json:"package_maintainers"`
	MainProgram string   `json:"package_mainProgram"`
	Programs    []string `json:"package_programs"`
	Outputs     []string `json:"package_outputs"`
	Platforms   []string `json:"package_platforms"`
	Position    string   `json:"package_position"`
	System      string   `json:"package_system"`
}

// result converts a package document to a result with inline details.
func (p nixPackage) result(channel string) Result {
	desc := p.Description
	if desc == "" && p.LongDesc != "" {
		desc = CleanText(p.LongDesc)
	}
	r := Result{
		Title:   p.AttrName,
		URL:     fmt.Sprintf("https://search.nixos.org/packages?channel=%s&show=%s", url.QueryEscape(channel), url.QueryEscape(p.AttrName)),
		Snippet: CleanText(desc),
		Meta:    strings.TrimSpace(p.Pversion + " · " + strings.Join(p.LicenseSet, ", ")),
	}
	add := func(label, value string) {
		if value = strings.TrimSpace(value); value != "" {
			r.Details = append(r.Details, Detail{Label: label, Value: value})
		}
	}
	add("version", p.Pversion)
	add("license", strings.Join(p.LicenseSet, ", "))
	add("homepage", firstOf(p.Homepage))
	add("platforms", nixPlatforms(p.Platforms))
	add("programs", strings.Join(p.Programs, ", "))
	add("outputs", strings.Join(p.Outputs, ", "))
	add("position", p.Position)
	add("maintainers", p.maintainers())
	add("install", fmt.Sprintf("nix shell nixpkgs#%s · nix profile add nixpkgs#%s", p.AttrName, p.AttrName))
	return r
}

func (p nixPackage) maintainers() string {
	names := make([]string, 0, len(p.Maintainers))
	for _, m := range p.Maintainers {
		if m.Github != "" {
			names = append(names, "@"+m.Github)
		} else if m.Name != "" {
			names = append(names, m.Name)
		}
	}
	return strings.Join(names, ", ")
}

// nixPlatforms keeps the platforms a person is likely to run on: the site
// lists every platform a package declares, which is noise in a terminal.
func nixPlatforms(all []string) string {
	seen := map[string]bool{}
	var out []string
	for _, p := range all {
		if !strings.HasSuffix(p, "-linux") && !strings.HasSuffix(p, "-darwin") {
			continue
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	sort.Strings(out)
	if len(out) > 4 {
		out = append(out[:4], "…")
	}
	return strings.Join(out, ", ")
}

func firstOf(s []string) string {
	if len(s) > 0 {
		return s[0]
	}
	return ""
}

// -------------------------------------------------------------- options

// NixOptions searches NixOS, Home Manager and nix-darwin options.
type NixOptions struct {
	base
	idx nixIndexer
}

func (o *NixOptions) SearchURL(q Query) string {
	ch, _ := NormalizeChannel(q.Channel)
	src, _ := NormalizeSource(q.Source)
	return fmt.Sprintf("https://search.nixos.org/options?channel=%s&source=%s&query=%s", url.QueryEscape(ch), url.QueryEscape(src), url.QueryEscape(q.Text))
}

func (o *NixOptions) Search(ctx context.Context, q Query) ([]Result, error) {
	if q.Kind != KindOptions {
		return nil, fmt.Errorf("nixopts searches options, not %s", q.Kind)
	}
	ch, err := NormalizeChannel(q.Channel)
	if err != nil {
		return nil, err
	}
	src, err := NormalizeSource(q.Source)
	if err != nil {
		return nil, err
	}
	typ, _ := nixOptionType(src)
	limit := limitOf(q, 10)
	body, _, err := o.client.Do(ctx, Request{
		Method:  http.MethodPost,
		URL:     o.idx.root() + "/" + o.idx.index(ctx, o.client, ch) + "/_search",
		Body:    strings.NewReader(string(mustJSON(nixQuery(q.Text, typ, limit, pageOf(q))))),
		Headers: nixAuth(),
	})
	if err != nil {
		return nil, fmt.Errorf("search.nixos.org: %w", err)
	}
	var resp struct {
		Hits struct {
			Hits []struct {
				Source nixOption `json:"_source"`
			} `json:"hits"`
		} `json:"hits"`
		Error any `json:"error"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("search.nixos.org: %w", err)
	}
	if resp.Error != nil && len(resp.Hits.Hits) == 0 {
		return nil, fmt.Errorf("search.nixos.org rejected the query: %v", resp.Error)
	}
	rs := make([]Result, 0, len(resp.Hits.Hits))
	for _, h := range resp.Hits.Hits {
		rs = append(rs, h.Source.result(ch, src))
	}
	if len(rs) == 0 {
		return nil, fmt.Errorf("no %s options match %q in channel %s", src, q.Text, ch)
	}
	return rs, nil
}

// nixOption is the subset of an option document the TUI shows.
type nixOption struct {
	Type        string `json:"type"`
	Name        string `json:"option_name"`
	OptionType  string `json:"option_type"`
	Default     string `json:"option_default"`
	Example     string `json:"option_example"`
	Description string `json:"option_description"`
	Source      string `json:"option_source"`
	Flake       string `json:"option_flake"`
}

func (o nixOption) result(channel, source string) Result {
	desc := CleanText(o.Description)
	r := Result{
		Title:   o.Name,
		URL:     fmt.Sprintf("https://search.nixos.org/options?channel=%s&source=%s&show=%s", url.QueryEscape(channel), url.QueryEscape(source), url.QueryEscape(o.Name)),
		Snippet: truncateRunes(desc, 400),
		Meta:    o.optionType(),
	}
	add := func(label, value string) {
		if value = strings.TrimSpace(value); value != "" {
			r.Details = append(r.Details, Detail{Label: label, Value: value})
		}
	}
	add("type", o.OptionType)
	add("default", o.Default)
	add("example", CleanText(o.Example))
	add("declared in", o.Source)
	add("flake", o.Flake)
	return r
}

func (o nixOption) optionType() string {
	t := o.OptionType
	if t == "" {
		return ""
	}
	return "type " + t
}

// nixQuery builds the Elasticsearch request. It follows the shape of the
// site's own query (attribute and name matches first, fuzzy fallback,
// description last) without copying its full weighting.
func nixQuery(text, docType string, limit, page int) map[string]any {
	from := 0
	if page > 1 {
		from = (page - 1) * limit
	}
	fields := []string{"option_name.edge^4", "option_name^3", "option_description.edge^0.5"}
	fuzzy := []string{"option_name^6", "option_description^1"}
	if docType == "package" {
		fields = []string{"package_attr_name.edge^4", "package_pname.edge^3", "package_description.edge^0.5"}
		fuzzy = []string{"package_attr_name^4", "package_pname^3", "package_programs^2", "package_mainProgram^2", "package_description^1"}
	}
	should := []any{
		map[string]any{"multi_match": map[string]any{
			"query": text, "type": "cross_fields", "operator": "and", "fields": fields,
		}},
		map[string]any{"multi_match": map[string]any{
			"query": text, "type": "best_fields", "fields": fuzzy,
			"fuzziness": "1", "prefix_length": 1, "minimum_should_match": "20%",
		}},
	}
	if docType == "package" {
		should = append(should, map[string]any{"term": map[string]any{"package_attr_name": text}})
	} else {
		// "nginx enable" should find services.nginx.enable: try the words
		// joined with dots as a substring of the attribute path.
		if dotted := strings.Join(strings.Fields(text), "."); dotted != text {
			should = append(should, map[string]any{"wildcard": map[string]any{
				"option_name": map[string]any{"value": "*" + dotted + "*", "boost": 12},
			}})
		}
		should = append(should, map[string]any{"prefix": map[string]any{
			"option_name.attr_path": map[string]any{"value": text, "boost": 20},
		}})
	}
	source := []string{"type", "package_attr_name", "package_pname", "package_pversion", "package_description", "package_longDescription",
		"package_homepage", "package_license_set", "package_maintainers", "package_mainProgram", "package_programs",
		"package_outputs", "package_platforms", "package_position", "package_system"}
	if docType != "package" {
		source = []string{"type", "option_name", "option_type", "option_default", "option_example", "option_description", "option_source", "option_flake"}
	}
	return map[string]any{
		"size":    limit,
		"from":    from,
		"_source": source,
		"query": map[string]any{"bool": map[string]any{
			"filter":               []any{map[string]any{"term": map[string]any{"type": docType}}},
			"should":               should,
			"minimum_should_match": 1,
		}},
		"sort": []any{"_score"},
	}
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		return []byte("{}")
	}
	return b
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n])) + "…"
}
