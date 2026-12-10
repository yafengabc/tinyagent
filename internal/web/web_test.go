package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestTavilySearch(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if got := r.Header.Get("Authorization"); got != "Bearer tvly-test" {
			t.Errorf("authorization = %q", got)
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req["query"] != "golang" {
			t.Errorf("query = %v", req["query"])
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"results":[
			{"title":"The Go Programming Language","url":"https://go.dev/","content":"Go is an open source language."},
			{"title":"Go Documentation","url":"https://go.dev/doc/","content":"Documentation."}
		]}`)
	}))
	defer srv.Close()

	c := New(Config{Provider: "tavily", APIKey: "tvly-test", Endpoint: srv.URL, MaxResults: 2})
	results, _, provider, err := c.Search(context.Background(), "golang", 0)
	if err != nil {
		t.Fatal(err)
	}
	if provider != "tavily" || len(results) != 2 || results[0].URL != "https://go.dev/" {
		t.Fatalf("provider=%q results=%+v", provider, results)
	}
	// Second call must hit the in-memory cache.
	if _, _, _, err := c.Search(context.Background(), "golang", 0); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("expected 1 request, got %d", calls)
	}
}

func TestAutoFallsBackToDDG(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer bad.Close()

	ddg := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "go docs" {
			t.Errorf("q = %q", r.URL.Query().Get("q"))
		}
		fmt.Fprint(w, `<html><body>
			<div class="result results_links">
				<a class="result__a" href="//duckduckgo.com/l/?uddg=https%3A%2F%2Fgo.dev%2Fdoc%2F&amp;rut=x">Go <b>Docs</b></a>
				<a class="result__snippet">The official <b>Go</b> documentation.</a>
			</div>
		</body></html>`)
	}))
	defer ddg.Close()
	old := ddgSearchURL
	ddgSearchURL = ddg.URL
	defer func() { ddgSearchURL = old }()

	c := New(Config{Provider: "auto", APIKey: "tvly-test", Endpoint: bad.URL})
	results, _, provider, err := c.Search(context.Background(), "go docs", 0)
	if err != nil {
		t.Fatal(err)
	}
	if provider != "duckduckgo" {
		t.Fatalf("provider = %q", provider)
	}
	if len(results) != 1 || results[0].Title != "Go Docs" ||
		results[0].URL != "https://go.dev/doc/" ||
		!strings.Contains(results[0].Snippet, "documentation") {
		t.Fatalf("results = %+v", results)
	}
}

func TestClawSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "OpenClaw AI" {
			t.Errorf("q = %q", r.URL.Query().Get("q"))
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"query":"OpenClaw AI","web":{"results":[
			{"title":"OpenClaw - AI Assistant","url":"https://openclaw.ai","description":"Powerful AI assistant..."},
			{"title":"OpenClaw Docs","url":"https://docs.openclaw.ai","description":"Documentation"}
		]}}`)
	}))
	defer srv.Close()

	c := New(Config{Provider: "claw", Endpoint: srv.URL, MaxResults: 2})
	results, _, provider, err := c.Search(context.Background(), "OpenClaw AI", 0)
	if err != nil {
		t.Fatal(err)
	}
	if provider != "claw" || len(results) != 2 {
		t.Fatalf("provider=%q results=%+v", provider, results)
	}
	if results[0].URL != "https://openclaw.ai" || results[0].Snippet != "Powerful AI assistant..." {
		t.Fatalf("results = %+v", results)
	}
}

func TestBingSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "golang" || r.URL.Query().Get("count") != "2" {
			t.Errorf("query = %q count = %q", r.URL.Query().Get("q"), r.URL.Query().Get("count"))
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><body><ol id="b_results">
			<li class="b_algo">
				<h2><a href="https://go.dev/">The Go Programming Language</a></h2>
				<div class="b_caption"><p>Go is an open source language.</p></div>
			</li>
			<li class="b_algo">
				<h2><a href="https://www.bing.com/ck/a?!&amp;&amp;p=abc&amp;u=a1aHR0cHM6Ly9leGFtcGxlLmNvbS9wYWdl">Example</a></h2>
				<p>Example snippet</p>
			</li>
		</ol></body></html>`)
	}))
	defer srv.Close()

	c := New(Config{Provider: "bing", Endpoint: srv.URL})
	results, _, provider, err := c.Search(context.Background(), "golang", 2)
	if err != nil {
		t.Fatal(err)
	}
	if provider != "bing" || len(results) != 2 {
		t.Fatalf("provider=%q results=%+v", provider, results)
	}
	if results[0].URL != "https://go.dev/" || results[1].URL != "https://example.com/page" {
		t.Fatalf("urls = %q %q", results[0].URL, results[1].URL)
	}
}

func TestProviderChain(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			http.Error(w, "tavily down", http.StatusInternalServerError)
			return
		}
		fmt.Fprint(w, `<html><body><ol><li class="b_algo">
			<h2><a href="https://example.com/">Example</a></h2><p>snippet</p>
		</li></ol></body></html>`)
	}))
	defer srv.Close()

	c := New(Config{Provider: "tavily,bing", APIKey: "test", Endpoint: srv.URL})
	results, _, used, err := c.Search(context.Background(), "x", 1)
	if err != nil {
		t.Fatal(err)
	}
	if used != "bing" || len(results) != 1 || results[0].URL != "https://example.com/" {
		t.Fatalf("used=%q results=%+v", used, results)
	}
}

func TestProviderChainSkipsMissingKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"web":{"results":[{"title":"Claw","url":"https://example.com/","description":"ok"}]}}`)
	}))
	defer srv.Close()

	c := New(Config{Provider: "metaso,claw", Endpoint: srv.URL})
	results, _, used, err := c.Search(context.Background(), "x", 1)
	if err != nil {
		t.Fatal(err)
	}
	if used != "claw" || len(results) != 1 {
		t.Fatalf("used=%q results=%+v", used, results)
	}
}

func TestProviderChainFallsThrough(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, `<html><body>no results here</body></html>`)
			return
		}
		fmt.Fprint(w, `{"errCode":0,"data":{"text":"metaso answer","references":[
			{"link":"https://example.com/","title":"Example","article_type":"doc","date":"2026","index":1}
		]}}`)
	}))
	defer srv.Close()

	c := New(Config{Provider: "bing,metaso", MetasoKey: "mk-test", Endpoint: srv.URL})
	results, answer, used, err := c.Search(context.Background(), "x", 1)
	if err != nil {
		t.Fatal(err)
	}
	if used != "metaso" || answer != "metaso answer" || len(results) == 0 {
		t.Fatalf("used=%q answer=%q results=%+v", used, answer, results)
	}
}

func TestMetasoSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer mk-test" {
			t.Errorf("authorization = %q", got)
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req["question"] != "golang" {
			t.Errorf("question = %v", req["question"])
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"errCode":0,"data":{"text":"Go is a language.","references":[
			{"link":"https://go.dev/","title":"The Go Programming Language","article_type":"doc","date":"2026年","index":1},
			{"link":"https://go.dev/doc/","title":"Documentation","article_type":"doc","date":"2026年","index":2}
		]}}`)
	}))
	defer srv.Close()

	c := New(Config{Provider: "metaso", MetasoKey: "mk-test", Endpoint: srv.URL})
	results, answer, provider, err := c.Search(context.Background(), "golang", 2)
	if err != nil {
		t.Fatal(err)
	}
	if provider != "metaso" || answer != "Go is a language." {
		t.Fatalf("provider=%q answer=%q", provider, answer)
	}
	if len(results) < 2 || results[0].URL != "https://go.dev/" {
		t.Fatalf("results = %+v", results)
	}
}

func TestMetasoErrCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"errCode":5000,"errMsg":"system error"}`)
	}))
	defer srv.Close()

	c := New(Config{Provider: "metaso", MetasoKey: "mk-test", Endpoint: srv.URL})
	if _, _, _, err := c.Search(context.Background(), "golang", 2); err == nil {
		t.Fatal("expected errCode error")
	}
}

func TestFetchHTML(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<html><head><title>Test Page</title><style>p{}</style></head>
			<body><h1>Hello</h1><p>World <b>now</b>.</p><script>bad()</script></body></html>`)
	}))
	defer srv.Close()

	c := New(Config{AllowPrivate: true})
	title, text, err := c.Fetch(context.Background(), srv.URL, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if title != "Test Page" {
		t.Fatalf("title = %q", title)
	}
	if !strings.Contains(text, "Hello") || !strings.Contains(text, "World now") {
		t.Fatalf("text = %q", text)
	}
	if strings.Contains(text, "bad()") || strings.Contains(text, "p{}") {
		t.Fatalf("script/style leaked: %q", text)
	}
}

func TestFetchRejectsLocal(t *testing.T) {
	c := New(Config{})
	if _, _, err := c.Fetch(context.Background(), "http://127.0.0.1:8080/", 100); err == nil {
		t.Fatal("expected loopback rejection")
	}
	if _, _, err := c.Fetch(context.Background(), "file:///etc/passwd", 100); err == nil {
		t.Fatal("expected scheme rejection")
	}
}
