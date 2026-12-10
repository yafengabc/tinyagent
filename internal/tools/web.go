package tools

import (
	"context"
	"fmt"
	"strings"
)

func registerWeb(add func(*Tool)) {
	add(&Tool{
		Name: "web_search",
		Desc: "联网搜索，返回标题、URL 和摘要。provider 由配置决定（Tavily 或 DuckDuckGo）。",
		Params: obj(map[string]any{
			"query": prop("string", "搜索关键词"),
			"count": prop("integer", "返回条数，默认取配置值（通常 5）"),
		}, "query"),
		Run: runWebSearch,
	})
	add(&Tool{
		Name: "web_fetch",
		Desc: "抓取网页并转成纯文本正文。只允许 http/https，阻止本机和私有地址。",
		Params: obj(map[string]any{
			"url":       prop("string", "网页 URL"),
			"max_chars": prop("integer", "最多返回字符数，默认 6000"),
		}, "url"),
		Run: runWebFetch,
	})
}

func runWebSearch(ctx context.Context, args map[string]any, env *Env) (string, error) {
	if env.Web == nil {
		return "", fmt.Errorf("ERR: web tools are not enabled")
	}
	query := strings.TrimSpace(toStr(args["query"]))
	if query == "" {
		return "", fmt.Errorf("ERR: missing query")
	}
	results, answer, provider, err := env.Web.Search(ctx, query, toInt(args["count"], 0))
	if err != nil {
		return "", err
	}
	if len(results) == 0 && answer == "" {
		return "no results", nil
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[via %s]\n", provider)
	if answer != "" {
		b.WriteString("answer:\n")
		b.WriteString(clipText(answer, 1500))
		b.WriteString("\n\nsources:\n")
	}
	for i, r := range results {
		fmt.Fprintf(&b, "%d. %s\n%s\n", i+1, strings.TrimSpace(r.Title), r.URL)
		if s := strings.TrimSpace(r.Snippet); s != "" {
			b.WriteString(clipText(s, 300) + "\n")
		}
	}
	return truncateBytes(b.String(), env.Caps.ToolOutBytes), nil
}

func runWebFetch(ctx context.Context, args map[string]any, env *Env) (string, error) {
	if env.Web == nil {
		return "", fmt.Errorf("ERR: web tools are not enabled")
	}
	rawURL := strings.TrimSpace(toStr(args["url"]))
	if rawURL == "" {
		return "", fmt.Errorf("ERR: missing url")
	}
	maxChars := toInt(args["max_chars"], 6000)
	if maxChars < 500 {
		maxChars = 500
	}
	if maxChars > 20000 {
		maxChars = 20000
	}
	title, text, err := env.Web.Fetch(ctx, rawURL, maxChars)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if title != "" {
		b.WriteString("title: " + title + "\n")
	}
	b.WriteString("url: " + rawURL + "\n\n")
	b.WriteString(text)
	return truncateBytes(b.String(), env.Caps.ToolOutBytes), nil
}
