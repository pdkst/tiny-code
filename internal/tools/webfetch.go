package tools

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	maxFetchBytes = 1 << 20 // 1 MiB download cap
	maxFetchOut   = 40_000  // characters fed back to the model
)

// --- web_fetch tool ---
type WebFetchTool struct{}

func (t *WebFetchTool) Name() string { return "web_fetch" }
func (t *WebFetchTool) Description() string {
	return "Fetch an HTTP(S) URL and return its content as plain text (HTML tags stripped). Use it to read documentation pages or raw files. Search engines need an API and are not supported; use a search MCP server for that."
}
func (t *WebFetchTool) Parameters() ToolParams {
	return ToolParams{
		Type: "object",
		Properties: map[string]ToolProperty{
			"url": {Type: "string", Description: "Absolute http:// or https:// URL to fetch"},
		},
		Required: []string{"url"},
	}
}
func (t *WebFetchTool) Execute(ctx context.Context, input map[string]string) (ToolResult, error) {
	url := strings.TrimSpace(input["url"])
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return ToolResult{Output: "url must start with http:// or https://", Failed: true}, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return ToolResult{Output: err.Error(), Failed: true}, nil
	}
	req.Header.Set("User-Agent", "tiny-code/1.0")
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return ToolResult{Output: err.Error(), Failed: true}, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return ToolResult{Output: fmt.Sprintf("HTTP %d for %s", resp.StatusCode, url), Failed: true}, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxFetchBytes))
	if err != nil {
		return ToolResult{Output: err.Error(), Failed: true}, nil
	}
	text := responseToText(resp.Header.Get("Content-Type"), string(body))
	if len([]rune(text)) > maxFetchOut {
		r := []rune(text)
		text = string(r[:maxFetchOut]) + "\n(content truncated)"
	}
	if strings.TrimSpace(text) == "" {
		return ToolResult{Output: "(empty body)", Failed: true}, nil
	}
	return ToolResult{Output: text}, nil
}

// responseToText returns JSON-ish bodies verbatim and strips HTML down to
// visible text with a crude but allocation-cheap tag skimmer.
func responseToText(contentType, body string) string {
	if strings.Contains(contentType, "html") {
		return htmlToText(body)
	}
	return body
}

func htmlToText(html string) string {
	var b strings.Builder
	inTag, inScript, inStyle := false, false, false
	var tag strings.Builder
	for _, r := range html {
		if inTag {
			if r == '>' {
				name := strings.ToLower(strings.TrimSpace(tag.String()))
				switch {
				case strings.HasPrefix(name, "script"):
					inScript = true
				case strings.HasPrefix(name, "style"):
					inStyle = true
				case strings.HasPrefix(name, "/script"):
					inScript = false
				case strings.HasPrefix(name, "/style"):
					inStyle = false
				}
				inTag = false
				tag.Reset()
			} else {
				tag.WriteRune(r)
			}
			continue
		}
		if r == '<' {
			inTag = true
			continue
		}
		if inScript || inStyle {
			continue
		}
		switch r {
		case '\n', '\t':
			// keep newlines, drop tabs
			if r == '\n' {
				b.WriteRune('\n')
			}
		case '&':
			b.WriteString("&")
		default:
			b.WriteRune(r)
		}
	}
	// Collapse runs of blank lines left by stripped markup.
	lines := strings.Split(b.String(), "\n")
	out := make([]string, 0, len(lines))
	prevBlank := true
	for _, l := range lines {
		if strings.TrimSpace(l) == "" {
			if !prevBlank {
				out = append(out, "")
				prevBlank = true
			}
			continue
		}
		out = append(out, strings.TrimSpace(l))
		prevBlank = false
	}
	return strings.Join(out, "\n")
}
