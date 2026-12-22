package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// Image search. Every engine that supports KindImages answers it in Search;
// the TUI switches to it with I (the current engine when it can, otherwise
// the default image engine). Results carry the picture, its size and the page
// it was found on.

// imageResult builds a result for an image hit. page is the page the image
// was found on (may be empty), full and thumb are the image itself and its
// preview.
func imageResult(engineName, title, full, thumb, page string, width, height int) Result {
	title = CleanText(title)
	if title == "" {
		title = path.Base(strings.SplitN(full, "?", 2)[0])
	}
	src := hostOf(page)
	if src == "" {
		src = hostOf(full)
	}
	r := Result{
		Title:  title,
		URL:    full,
		Engine: engineName,
		Image:  &Image{Full: full, Thumb: thumb, Width: width, Height: height, Format: imageFormat(full), Source: page, PageTitle: CleanText(title)},
	}
	var meta []string
	if width > 0 && height > 0 {
		meta = append(meta, fmt.Sprintf("%d×%d", width, height))
	}
	if f := r.Image.Format; f != "" {
		meta = append(meta, f)
	}
	if src != "" {
		meta = append(meta, src)
	}
	r.Meta = strings.Join(meta, " · ")
	add := func(label, value string) {
		if value = strings.TrimSpace(value); value != "" {
			r.Details = append(r.Details, Detail{Label: label, Value: value})
		}
	}
	add("image", full)
	add("page", page)
	add("found on", hostOf(page))
	return r
}

// imageFormat guesses the format from the URL.
func imageFormat(u string) string {
	ext := strings.ToLower(path.Ext(strings.SplitN(u, "?", 2)[0]))
	switch ext {
	case ".jpg", ".jpeg":
		return "jpeg"
	case ".png":
		return "png"
	case ".gif":
		return "gif"
	case ".webp":
		return "webp"
	case ".svg":
		return "svg"
	case ".avif":
		return "avif"
	}
	return ""
}

// ---------------------------------------------------------------- DuckDuckGo

// ddgVQD extracts the vqd token DuckDuckGo's image endpoint requires.
var ddgVQD = regexp.MustCompile(`vqd["']?\s*[:=]\s*["']?([\d-]+)`)

func (d *DuckDuckGo) images(ctx context.Context, q Query) ([]Result, error) {
	limit := limitOf(q, 30)
	page := pageOf(q)
	vqdURL, ijsURL := d.vqdURL, d.imageURL
	if vqdURL == "" {
		vqdURL = "https://duckduckgo.com/?q=" + url.QueryEscape(q.Text) + "&iax=images&ia=images"
	}
	if ijsURL == "" {
		ijsURL = "https://duckduckgo.com/i.js"
	}
	// The token comes from the search page and is bound to the query.
	body, _, err := d.client.Do(ctx, Request{URL: vqdURL, Headers: d.headers(nil)})
	if err != nil {
		return nil, fmt.Errorf("duckduckgo images: %w", err)
	}
	m := ddgVQD.FindSubmatch(body)
	if len(m) < 2 {
		return nil, errors.New("duckduckgo images: no search token in the response (it may be rate limiting this IP)")
	}
	v := url.Values{"l": {"us-en"}, "o": {"json"}, "q": {q.Text}, "vqd": {string(m[1])}}
	if page > 1 {
		v.Set("s", fmt.Sprint((page-1)*limit))
	}
	var resp struct {
		Results []struct {
			Title     string `json:"title"`
			URL       string `json:"url"`
			Image     string `json:"image"`
			Thumbnail string `json:"thumbnail"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
			Source    string `json:"source"`
		} `json:"results"`
	}
	if err := d.client.JSON(ctx, Request{
		URL:     ijsURL + "?" + v.Encode(),
		Headers: d.headers(map[string]string{"Referer": "https://duckduckgo.com/"}),
	}, &resp); err != nil {
		return nil, fmt.Errorf("duckduckgo images: %w", err)
	}
	rs := make([]Result, 0, len(resp.Results))
	for _, it := range resp.Results {
		if it.Image == "" {
			continue
		}
		r := imageResult(d.name, it.Title, it.Image, it.Thumbnail, it.URL, it.Width, it.Height)
		if it.Source != "" {
			r.Meta += " · " + strings.ToLower(it.Source)
		}
		rs = append(rs, r)
	}
	if len(rs) == 0 {
		return nil, errors.New("duckduckgo images: no results")
	}
	return trimResults(rs, limit), nil
}

// ---------------------------------------------------------------------- Bing

// bingImage is one entry of Bing's image JSON payload.
type bingImage struct {
	MediaURL string `json:"murl"`
	ThumbURL string `json:"turl"`
	PageURL  string `json:"purl"`
	Title    string `json:"t"`
}

func (b *Bing) images(ctx context.Context, q Query) ([]Result, error) {
	limit := limitOf(q, 35)
	v := url.Values{
		"q":       {q.Text},
		"first":   {fmt.Sprint((pageOf(q)-1)*limit + 1)},
		"count":   {fmt.Sprint(limit)},
		"mmasync": {"1"},
	}
	endpoint := b.imagesURL
	if endpoint == "" {
		endpoint = "https://www.bing.com/images/async"
	}
	body, _, err := b.client.Do(ctx, Request{URL: endpoint + "?" + v.Encode(), Headers: b.headers(nil)})
	if err != nil {
		return nil, fmt.Errorf("bing images: %w", err)
	}
	rs := parseBingImages(string(body))
	if len(rs) == 0 {
		return nil, errors.New("bing images: no parseable results (it may be blocking automated requests)")
	}
	for i := range rs {
		rs[i] = imageResult(b.name, rs[i].Title, rs[i].Image.Full, rs[i].Image.Thumb, rs[i].Image.Source, rs[i].Image.Width, rs[i].Image.Height)
	}
	return trimResults(rs, limit), nil
}

// parseBingImages reads the JSON payload Bing puts in each iusc anchor.
func parseBingImages(body string) []Result {
	var rs []Result
	rest := body
	for {
		i := strings.Index(rest, `class="iusc"`)
		if i < 0 {
			break
		}
		rest = rest[i:]
		j := strings.Index(rest, ` m="`)
		if j < 0 {
			break
		}
		rest = rest[j+len(` m="`):]
		end := strings.Index(rest, `"`)
		if end < 0 {
			break
		}
		raw := html.UnescapeString(rest[:end])
		rest = rest[end:]
		var im bingImage
		if err := json.Unmarshal([]byte(raw), &im); err != nil || im.MediaURL == "" {
			continue
		}
		// The tile shows the original size in a "nowrap" span after the JSON.
		w, h := bingSize(rest)
		rs = append(rs, imageResult("bing", im.Title, im.MediaURL, im.ThumbURL, im.PageURL, w, h))
	}
	return rs
}

// bingSize reads the "4000×2666" span that follows a Bing image tile.
func bingSize(rest string) (int, int) {
	i := strings.Index(rest, `class="nowrap"`)
	if i < 0 || i > 4000 {
		return 0, 0
	}
	end := strings.IndexByte(rest[i:], '<')
	if end < 0 {
		return 0, 0
	}
	text := rest[i : i+end]
	if j := strings.Index(text, ">"); j >= 0 {
		text = text[j+1:]
	}
	text = html.UnescapeString(text)
	// "4000 x 2666" or "4000×2666": two runs of digits around a separator.
	digits := ""
	var w, h int
	for _, r := range text {
		switch {
		case r >= '0' && r <= '9':
			digits += string(r)
		case digits != "" && w == 0:
			w, _ = strconv.Atoi(digits)
			digits = ""
		}
	}
	if w > 0 && digits != "" {
		h, _ = strconv.Atoi(digits)
	}
	return w, h
}

// -------------------------------------------------------------------- Google

func (g *Google) images(ctx context.Context, q Query) ([]Result, error) {
	key, err := g.cfg.Secret(ctx, "api_key")
	if err != nil {
		return nil, err
	}
	cx, err := g.cfg.Secret(ctx, "cx")
	if err != nil {
		return nil, err
	}
	if key == "" || cx == "" {
		return nil, &AuthError{Engine: "google", Hint: "set [engines.google] api_key and cx to search images"}
	}
	n := min(limitOf(q, 10), 10)
	v := url.Values{"key": {key}, "cx": {cx}, "q": {q.Text}, "searchType": {"image"}, "num": {fmt.Sprint(n)}}
	if p := pageOf(q); p > 1 {
		v.Set("start", fmt.Sprint((p-1)*n+1))
	}
	var resp struct {
		Items []struct {
			Title   string `json:"title"`
			Link    string `json:"link"`
			Snippet string `json:"snippet"`
			Image   struct {
				ContextLink   string `json:"contextLink"`
				ThumbnailLink string `json:"thumbnailLink"`
				Width         int    `json:"width"`
				Height        int    `json:"height"`
			} `json:"image"`
		} `json:"items"`
	}
	if err := g.client.JSON(ctx, Request{URL: "https://www.googleapis.com/customsearch/v1?" + v.Encode(), Headers: g.headers(nil)}, &resp); err != nil {
		return nil, err
	}
	rs := make([]Result, 0, len(resp.Items))
	for _, it := range resp.Items {
		if it.Link == "" {
			continue
		}
		rs = append(rs, imageResult(g.name, it.Title, it.Link, it.Image.ThumbnailLink, it.Image.ContextLink, it.Image.Width, it.Image.Height))
	}
	return rs, nil
}

// --------------------------------------------------------------------- Brave

func (b *Brave) images(ctx context.Context, q Query) ([]Result, error) {
	key, err := b.cfg.Secret(ctx, "api_key")
	if err != nil {
		return nil, err
	}
	if key == "" {
		return nil, &AuthError{Engine: "brave", Hint: "set [engines.brave] api_key (https://brave.com/search/api/)"}
	}
	n := min(limitOf(q, 20), 100)
	v := url.Values{"q": {q.Text}, "count": {fmt.Sprint(n)}}
	if p := pageOf(q); p > 1 {
		v.Set("offset", fmt.Sprint(p-1))
	}
	var resp struct {
		Results []struct {
			Title     string `json:"title"`
			URL       string `json:"url"`
			Source    string `json:"source"`
			Thumbnail struct {
				Src    string `json:"src"`
				Width  int    `json:"width"`
				Height int    `json:"height"`
			} `json:"thumbnail"`
			Properties struct {
				URL    string `json:"url"`
				Width  int    `json:"width"`
				Height int    `json:"height"`
			} `json:"properties"`
		} `json:"results"`
	}
	err = b.client.JSON(ctx, Request{
		URL:     "https://api.search.brave.com/res/v1/images/search?" + v.Encode(),
		Headers: b.headers(map[string]string{"X-Subscription-Token": key}),
	}, &resp)
	if err != nil {
		return nil, err
	}
	rs := make([]Result, 0, len(resp.Results))
	for _, it := range resp.Results {
		full := it.Properties.URL
		if full == "" {
			full = it.URL
		}
		if full == "" {
			continue
		}
		w, h := it.Properties.Width, it.Properties.Height
		if w == 0 {
			w, h = it.Thumbnail.Width, it.Thumbnail.Height
		}
		rs = append(rs, imageResult(b.name, it.Title, full, it.Thumbnail.Src, it.Source, w, h))
	}
	return rs, nil
}

// ---------------------------------------------------------------------- Kagi

func (k *Kagi) images(ctx context.Context, q Query) ([]Result, error) {
	key, err := k.cfg.Secret(ctx, "api_key")
	if err != nil {
		return nil, err
	}
	if key == "" {
		// A Session Link token can search images through the no-JS images
		// page, which is rendered server side.
		tok, terr := k.cfg.Secret(ctx, "token")
		if terr != nil {
			return nil, terr
		}
		if tok == "" {
			return nil, &AuthError{Engine: "kagi", Hint: "image search needs an api_key or a Session Link token"}
		}
		return k.htmlImages(ctx, q, kagiToken(tok))
	}
	payload, err := json.Marshal(map[string]any{"query": q.Text, "workflow": "images", "limit": limitOf(q, 30)})
	if err != nil {
		return nil, err
	}
	endpoint := k.apiURL
	if endpoint == "" {
		endpoint = kagiSearchAPI
	}
	var resp struct {
		Data *struct {
			Image []struct {
				URL   string `json:"url"`
				Title string `json:"title"`
				Image struct {
					URL    string `json:"url"`
					Width  int    `json:"width"`
					Height int    `json:"height"`
				} `json:"image"`
			} `json:"image"`
		} `json:"data"`
		Errors []struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"errors"`
	}
	body, _, err := k.client.Do(ctx, Request{
		Method: http.MethodPost,
		URL:    endpoint,
		Body:   strings.NewReader(string(payload)),
		Headers: k.headers(map[string]string{
			"Authorization": "Bearer " + key,
			"Content-Type":  "application/json",
			"Accept":        "application/json",
		}),
	})
	if err != nil {
		return nil, err
	}
	if len(resp.Errors) == 0 && len(body) > 0 {
		if uerr := json.Unmarshal(body, &resp); uerr != nil {
			return nil, fmt.Errorf("decode response from %s: %w", hostOf(endpoint), uerr)
		}
	}
	if len(resp.Errors) > 0 {
		return nil, errors.New("kagi images: " + resp.Errors[0].Message)
	}
	var rs []Result
	if resp.Data != nil {
		for _, it := range resp.Data.Image {
			full := it.Image.URL
			if full == "" {
				full = it.URL
			}
			if full == "" {
				continue
			}
			rs = append(rs, imageResult(k.name, it.Title, full, it.Image.URL, it.URL, it.Image.Width, it.Image.Height))
		}
	}
	return rs, nil
}

// htmlImages scrapes Kagi's server-rendered image page. Each tile carries the
// real image (data-content_url), the page it came from and its size, and the
// thumbnail is a signed proxy URL that needs no session.
func (k *Kagi) htmlImages(ctx context.Context, q Query, tok string) ([]Result, error) {
	endpoint := k.htmlURL
	if endpoint == "" {
		endpoint = "https://kagi.com/images"
	} else {
		// The test override points at one server; the images page lives beside
		// the search page it stands in for.
		endpoint = strings.TrimSuffix(endpoint, "/html/search") + "/images"
	}
	body, _, final, err := k.client.DoFinal(ctx, Request{
		URL:     endpoint + "?q=" + url.QueryEscape(q.Text),
		Headers: k.kagiHeaders(tok),
	})
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	var rs []Result
	doc.Find("div._0_image_item, div.item._0_image_item").Each(func(_ int, s *goquery.Selection) {
		full, _ := s.Attr("data-content_url")
		title, _ := s.Attr("data-title")
		page, _ := s.Attr("data-host_url")
		thumb, _ := s.Find("img._0_img_src").First().Attr("src")
		if full == "" {
			return
		}
		w := atoiOr(s.AttrOr("data-width", "0"), 0)
		h := atoiOr(s.AttrOr("data-height", "0"), 0)
		rs = append(rs, imageResult(k.name, title, full, thumb, page, w, h))
	})
	if len(rs) == 0 {
		page := strings.ToLower(doc.Find("title").Text() + doc.Text())
		if isChallengePage(page) {
			u := ""
			if final != nil {
				u = final.String()
			}
			return nil, &ChallengeError{Engine: "kagi", URL: u, Hint: "open the challenge in a browser, solve it, then retry"}
		}
		return nil, errors.New("kagi returned no parseable image results (is the session token valid?)")
	}
	return trimResults(rs, limitOf(q, 30)), nil
}

// atoiOr parses an integer attribute, falling back to def.
func atoiOr(s string, def int) int {
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return def
	}
	return n
}

// ------------------------------------------------------------------- SearXNG

func (s *SearXNG) images(ctx context.Context, q Query) ([]Result, error) {
	if s.cfg.BaseURL == "" {
		return nil, &AuthError{Engine: s.name, Hint: "set base_url to a SearXNG instance with the json format enabled"}
	}
	v := url.Values{"q": {q.Text}, "format": {"json"}, "categories": {"images"}, "pageno": {fmt.Sprint(pageOf(q))}}
	var resp struct {
		Results []struct {
			Title     string `json:"title"`
			URL       string `json:"url"`
			ImgSrc    string `json:"img_src"`
			Thumbnail string `json:"thumbnail_src"`
			Width     int    `json:"width"`
			Height    int    `json:"height"`
			Source    string `json:"source"`
		} `json:"results"`
	}
	if err := s.client.JSON(ctx, Request{URL: s.baseURL() + "/search?" + v.Encode(), Headers: s.headers(nil)}, &resp); err != nil {
		return nil, err
	}
	rs := make([]Result, 0, len(resp.Results))
	for _, it := range resp.Results {
		if it.ImgSrc == "" {
			continue
		}
		rs = append(rs, imageResult(s.name, it.Title, it.ImgSrc, it.Thumbnail, it.URL, it.Width, it.Height))
	}
	return rs, nil
}
