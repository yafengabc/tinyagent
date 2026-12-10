package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const (
	defaultTavily = "https://api.tavily.com/search"
	defaultClaw   = "https://www.claw-search.com/api/search"
	defaultMetaso = "https://metaso.cn/api/open/search/v2"
	defaultBing   = "https://cn.bing.com/search"
	defaultUA     = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0 Safari/537.36 TinyAgent/0.1"
	cacheTTL      = 10 * time.Minute
	maxBody       = 4 << 20
)

// ddgSearchURL is a variable so tests can point it at an httptest server.
var ddgSearchURL = "https://html.duckduckgo.com/html/"

type Config struct {
	Provider   string
	APIKey     string
	MetasoKey  string
	Endpoint   string
	MaxResults int
	Timeout    time.Duration
	// AllowPrivate is for tests only; it disables the loopback/private-IP guard.
	AllowPrivate bool
}

type Result struct {
	Title   string
	URL     string
	Snippet string
}

type cacheEntry struct {
	at       time.Time
	results  []Result
	answer   string
	provider string
}

type Client struct {
	cfg   Config
	http  *http.Client
	mu    sync.Mutex
	cache map[string]cacheEntry
}

func New(cfg Config) *Client {
	if cfg.MaxResults <= 0 {
		cfg.MaxResults = 5
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 20 * time.Second
	}
	hc := &http.Client{Timeout: cfg.Timeout}
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("too many redirects")
		}
		return checkURL(req.Context(), req.URL, cfg.AllowPrivate)
	}
	return &Client{cfg: cfg, http: hc, cache: map[string]cacheEntry{}}
}

// Search tries the configured provider chain in order and returns the first
// success. web.provider accepts one name or a comma-separated chain, e.g.
// "bing,metaso,tavily".
func (c *Client) Search(ctx context.Context, query string, n int) ([]Result, string, string, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, "", "", fmt.Errorf("empty query")
	}
	if n <= 0 || n > 20 {
		n = c.cfg.MaxResults
	}
	chain := c.chain()
	key := fmt.Sprintf("%s|%s|%d", strings.Join(chain, ","), query, n)
	c.mu.Lock()
	if e, ok := c.cache[key]; ok && time.Since(e.at) < cacheTTL {
		c.mu.Unlock()
		return e.results, e.answer, e.provider, nil
	}
	c.mu.Unlock()

	results, answer, used, err := c.searchChain(ctx, chain, query, n)
	if err != nil {
		return nil, "", "", err
	}
	c.mu.Lock()
	c.cache[key] = cacheEntry{at: time.Now(), results: results, answer: answer, provider: used}
	c.mu.Unlock()
	return results, answer, used, nil
}

func (c *Client) chain() []string {
	raw := strings.ToLower(strings.TrimSpace(c.cfg.Provider))
	if raw == "" || raw == "auto" {
		if strings.TrimSpace(c.cfg.APIKey) != "" {
			return []string{"tavily", "duckduckgo"}
		}
		return []string{"duckduckgo"}
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		return []string{"duckduckgo"}
	}
	return out
}

func (c *Client) searchChain(ctx context.Context, chain []string, query string, n int) ([]Result, string, string, error) {
	var errs []string
	single := len(chain) == 1
	for _, p := range chain {
		switch p {
		case "tavily":
			if strings.TrimSpace(c.cfg.APIKey) == "" {
				errs = append(errs, "tavily: api_key not configured")
				continue
			}
		case "metaso":
			if strings.TrimSpace(c.cfg.MetasoKey) == "" &&
				!(single && strings.TrimSpace(c.cfg.APIKey) != "") {
				errs = append(errs, "metaso: metaso_key not configured")
				continue
			}
		}
		res, answer, used, err := c.searchOne(ctx, p, query, n)
		if err != nil {
			errs = append(errs, p+": "+err.Error())
			continue
		}
		if len(res) == 0 && answer == "" {
			errs = append(errs, p+": no results")
			continue
		}
		return res, answer, used, nil
	}
	if len(errs) == 0 {
		errs = append(errs, "no provider configured")
	}
	return nil, "", "", fmt.Errorf("all providers failed: %s", strings.Join(errs, "; "))
}

func (c *Client) searchOne(ctx context.Context, prov, query string, n int) ([]Result, string, string, error) {
	switch prov {
	case "tavily":
		res, err := c.searchTavily(ctx, query, n)
		return res, "", "tavily", err
	case "duckduckgo":
		res, err := c.searchDDG(ctx, query, n)
		return res, "", "duckduckgo", err
	case "claw":
		res, err := c.searchClaw(ctx, query, n)
		return res, "", "claw", err
	case "metaso":
		res, answer, err := c.searchMetaso(ctx, query, n)
		return res, answer, "metaso", err
	case "bing":
		res, err := c.searchBing(ctx, query, n)
		return res, "", "bing", err
	default:
		return nil, "", prov, fmt.Errorf("web: unknown provider %q", prov)
	}
}

func (c *Client) searchTavily(ctx context.Context, query string, n int) ([]Result, error) {
	endpoint := strings.TrimSpace(c.cfg.Endpoint)
	if endpoint == "" {
		endpoint = defaultTavily
	}
	body := map[string]any{
		"query":               query,
		"max_results":         n,
		"search_depth":        "basic",
		"include_answer":      false,
		"include_images":      false,
		"include_raw_content": false,
	}
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("tavily: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var out struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&out); err != nil {
		return nil, fmt.Errorf("tavily: %w", err)
	}
	results := make([]Result, 0, len(out.Results))
	for _, r := range out.Results {
		if r.URL == "" {
			continue
		}
		results = append(results, Result{Title: r.Title, URL: r.URL, Snippet: r.Content})
		if len(results) >= n {
			break
		}
	}
	return results, nil
}

func (c *Client) searchClaw(ctx context.Context, query string, n int) ([]Result, error) {
	endpoint := strings.TrimSpace(c.cfg.Endpoint)
	if endpoint == "" {
		endpoint = defaultClaw
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"?q="+url.QueryEscape(query), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("claw: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var out struct {
		Web struct {
			Results []struct {
				Title       string `json:"title"`
				URL         string `json:"url"`
				Description string `json:"description"`
				Snippet     string `json:"snippet"`
			} `json:"results"`
		} `json:"web"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&out); err != nil {
		return nil, fmt.Errorf("claw: %w", err)
	}
	results := make([]Result, 0, len(out.Web.Results))
	for _, r := range out.Web.Results {
		if r.URL == "" {
			continue
		}
		snippet := r.Description
		if snippet == "" {
			snippet = r.Snippet
		}
		results = append(results, Result{Title: r.Title, URL: r.URL, Snippet: snippet})
		if len(results) >= n {
			break
		}
	}
	if len(results) == 0 {
		return nil, fmt.Errorf("claw: no results")
	}
	return results, nil
}

func (c *Client) searchBing(ctx context.Context, query string, n int) ([]Result, error) {
	endpoint := strings.TrimSpace(c.cfg.Endpoint)
	if endpoint == "" {
		endpoint = defaultBing
	}
	u := fmt.Sprintf("%s?q=%s&count=%d", endpoint, url.QueryEscape(query), n)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("bing: HTTP %d", resp.StatusCode)
	}
	doc, err := html.Parse(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	results := parseBing(doc, n)
	if len(results) == 0 {
		return nil, fmt.Errorf("bing: no results (blocked or layout changed)")
	}
	return results, nil
}

func parseBing(doc *html.Node, n int) []Result {
	var out []Result
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if len(out) >= n {
			return
		}
		if node.Type == html.ElementNode && node.Data == "li" && strings.Contains(classOf(node), "b_algo") {
			h2 := findNode(node, "h2")
			if h2 != nil {
				if a := findNode(h2, "a"); a != nil {
					href := decodeBingURL(attr(a, "href"))
					title := strings.TrimSpace(textOf(a))
					snippet := ""
					if p := findNode(node, "p"); p != nil {
						snippet = strings.TrimSpace(textOf(p))
						snippet = strings.TrimSpace(strings.TrimSuffix(snippet, "…阅读更多"))
						snippet = strings.TrimSpace(strings.TrimSuffix(snippet, "阅读更多"))
					}
					if href != "" && title != "" {
						out = append(out, Result{Title: title, URL: href, Snippet: snippet})
					}
				}
			}
			return
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return out
}

func decodeBingURL(href string) string {
	href = html.UnescapeString(strings.TrimSpace(href))
	u, err := url.Parse(href)
	if err != nil {
		return href
	}
	if strings.Contains(u.Host, "bing.com") && strings.HasPrefix(u.Path, "/ck/a") {
		if v := u.Query().Get("u"); strings.HasPrefix(v, "a1") {
			if b, err := base64.RawURLEncoding.DecodeString(v[2:]); err == nil && len(b) > 0 {
				return string(b)
			}
		}
	}
	return href
}

func (c *Client) searchMetaso(ctx context.Context, query string, n int) ([]Result, string, error) {
	key := strings.TrimSpace(c.cfg.MetasoKey)
	if key == "" {
		key = strings.TrimSpace(c.cfg.APIKey)
	}
	if key == "" {
		return nil, "", fmt.Errorf("web: metaso_key is not configured")
	}
	endpoint := strings.TrimSpace(c.cfg.Endpoint)
	if endpoint == "" {
		endpoint = defaultMetaso
	}
	body, err := json.Marshal(map[string]any{"question": query})
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, "", fmt.Errorf("metaso: HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var out struct {
		ErrCode int    `json:"errCode"`
		ErrMsg  string `json:"errMsg"`
		Data    struct {
			Text       string `json:"text"`
			References []struct {
				Link        string `json:"link"`
				Title       string `json:"title"`
				ArticleType string `json:"article_type"`
				Date        string `json:"date"`
				Index       int    `json:"index"`
			} `json:"references"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&out); err != nil {
		return nil, "", fmt.Errorf("metaso: %w", err)
	}
	if out.ErrCode != 0 {
		return nil, "", fmt.Errorf("metaso: %s (code %d)", out.ErrMsg, out.ErrCode)
	}
	limit := n
	if limit < 20 {
		limit = 20
	}
	if limit > 30 {
		limit = 30
	}
	results := make([]Result, 0, len(out.Data.References))
	for _, r := range out.Data.References {
		if r.Link == "" {
			continue
		}
		snippet := strings.TrimSpace(strings.TrimSpace(r.ArticleType) + " " + strings.TrimSpace(r.Date))
		results = append(results, Result{Title: r.Title, URL: r.Link, Snippet: snippet})
		if len(results) >= limit {
			break
		}
	}
	answer := strings.TrimSpace(out.Data.Text)
	if len(results) == 0 && answer == "" {
		return nil, "", fmt.Errorf("metaso: no results")
	}
	return results, answer, nil
}

func (c *Client) searchDDG(ctx context.Context, query string, n int) ([]Result, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ddgSearchURL+"?q="+url.QueryEscape(query), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("duckduckgo: HTTP %d", resp.StatusCode)
	}
	doc, err := html.Parse(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}
	results := parseDDG(doc, n)
	if len(results) == 0 {
		return nil, fmt.Errorf("duckduckgo: no results (blocked or rate-limited)")
	}
	return results, nil
}

func parseDDG(doc *html.Node, n int) []Result {
	var out []Result
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if len(out) >= n {
			return
		}
		if node.Type == html.ElementNode {
			cls := classOf(node)
			switch {
			case strings.Contains(cls, "result__a"):
				title := strings.TrimSpace(textOf(node))
				href := decodeDDGURL(attr(node, "href"))
				if title != "" && href != "" {
					out = append(out, Result{Title: title, URL: href})
				}
			case strings.Contains(cls, "result__snippet") && len(out) > 0:
				if out[len(out)-1].Snippet == "" {
					out[len(out)-1].Snippet = strings.TrimSpace(textOf(node))
				}
			}
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return out
}

func decodeDDGURL(href string) string {
	href = html.UnescapeString(strings.TrimSpace(href))
	if strings.HasPrefix(href, "//") {
		href = "https:" + href
	}
	u, err := url.Parse(href)
	if err != nil {
		return href
	}
	if v := u.Query().Get("uddg"); v != "" {
		return v
	}
	return href
}

// Fetch downloads a page and converts HTML to plain text.
func (c *Client) Fetch(ctx context.Context, rawURL string, maxChars int) (title, text string, err error) {
	if maxChars <= 0 {
		maxChars = 6000
	}
	if maxChars > 40000 {
		maxChars = 40000
	}
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", "", err
	}
	if err := checkURL(ctx, u, c.cfg.AllowPrivate); err != nil {
		return "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", defaultUA)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain,application/json;q=0.8,*/*;q=0.5")
	resp, err := c.http.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("fetch: HTTP %d", resp.StatusCode)
	}
	limited := io.LimitReader(resp.Body, maxBody)
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if ct == "" || strings.Contains(ct, "html") || strings.Contains(ct, "xml") {
		var r io.Reader = limited
		if cr, err := charset.NewReader(limited, ct); err == nil {
			r = cr
		}
		doc, err := html.Parse(r)
		if err != nil {
			return "", "", err
		}
		title = strings.TrimSpace(textOf(findNode(doc, "title")))
		text = extractText(doc)
	} else {
		b, err := io.ReadAll(limited)
		if err != nil {
			return "", "", err
		}
		text = string(b)
	}
	text = normalizeText(text)
	if runes := []rune(text); len(runes) > maxChars {
		text = string(runes[:maxChars]) + "\n[...truncated]"
	}
	return title, text, nil
}

func checkURL(ctx context.Context, u *url.URL, allowPrivate bool) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("only http/https URLs are allowed")
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return fmt.Errorf("missing host")
	}
	if allowPrivate {
		return nil
	}
	if host == "localhost" || strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") || strings.HasSuffix(host, ".lan") {
		return fmt.Errorf("local host %q is not allowed", host)
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return fmt.Errorf("resolve %s: %w", host, err)
	}
	for _, ip := range ips {
		a := ip.IP
		if a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast() ||
			a.IsLinkLocalMulticast() || a.IsUnspecified() || a.IsMulticast() {
			return fmt.Errorf("private/local address %s is not allowed", a)
		}
	}
	return nil
}

func classOf(n *html.Node) string {
	return attr(n, "class")
}

func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, name) {
			return a.Val
		}
	}
	return ""
}

func textOf(n *html.Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(x *html.Node) {
		if x.Type == html.TextNode {
			b.WriteString(x.Data)
			return
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func findNode(n *html.Node, tag string) *html.Node {
	if n.Type == html.ElementNode && strings.EqualFold(n.Data, tag) {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if r := findNode(c, tag); r != nil {
			return r
		}
	}
	return nil
}

var blockTags = map[string]bool{
	"p": true, "div": true, "br": true, "li": true, "tr": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"section": true, "article": true, "header": true, "footer": true, "nav": true,
	"pre": true, "table": true, "ul": true, "ol": true, "blockquote": true,
}

var skipTags = map[string]bool{
	"script": true, "style": true, "noscript": true, "template": true, "svg": true, "head": true,
}

func extractText(doc *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && (skipTags[n.Data] || n.Data == "head") {
			return
		}
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
			return
		}
		if n.Type == html.ElementNode && blockTags[n.Data] {
			b.WriteString("\n")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if n.Type == html.ElementNode && blockTags[n.Data] {
			b.WriteString("\n")
		}
	}
	body := findNode(doc, "body")
	if body != nil {
		walk(body)
	} else {
		walk(doc)
	}
	return b.String()
}

func normalizeText(s string) string {
	lines := strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, line := range lines {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" {
			blank++
			if blank > 1 {
				continue
			}
		} else {
			blank = 0
		}
		out = append(out, line)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}
