package mcptools

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/edsonmsantos/browser-bridge/relay"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func textResult(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: s},
		},
	}
}

func errResult(s string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: s},
		},
		IsError: true,
	}
}

func jsonResult(v any) *mcp.CallToolResult {
	b, err := json.MarshalIndent(v, "", " ")
	if err != nil {
		return textResult(fmt.Sprintf("%v", v))
	}
	return textResult(string(b))
}

func imageResult(b64Data, mimeType, caption string) *mcp.CallToolResult {
	rawBytes, err := base64.StdEncoding.DecodeString(b64Data)
	if err != nil {
		rawBytes = []byte(b64Data)
	}
	contents := []mcp.Content{
		&mcp.ImageContent{
			Data:     rawBytes,
			MIMEType: mimeType,
		},
	}
	if caption != "" {
		contents = append(contents, &mcp.TextContent{Text: caption})
	}
	return &mcp.CallToolResult{
		Content: contents,
	}
}

func parseMap(raw any) map[string]any {
	if raw == nil {
		return make(map[string]any)
	}
	if m, ok := raw.(map[string]any); ok {
		return m
	}
	var m map[string]any
	b, err := json.Marshal(raw)
	if err == nil {
		_ = json.Unmarshal(b, &m)
	}
	if m == nil {
		m = make(map[string]any)
	}
	return m
}

func errMsg(err error) string {
	if err == nil {
		return ""
	}
	if be, ok := err.(*relay.BridgeError); ok && be.Code == "NO_BROWSER" {
		return be.Message
	}
	return err.Error()
}

type FrameSection struct {
	FrameID  int              `json:"frameId"`
	URL      string           `json:"url"`
	Meta     map[string]any   `json:"meta"`
	Text     string           `json:"text"`
	Headings []map[string]any `json:"headings"`
	Links    []map[string]any `json:"links"`
}

func sectionText(fr map[string]any, withLinks bool) []string {
	var out []string
	if meta, ok := fr["meta"].(map[string]any); ok {
		if desc, ok := meta["description"].(string); ok && desc != "" {
			out = append(out, fmt.Sprintf("Descrição: %s", desc))
		}
	}
	if headings, ok := fr["headings"].([]any); ok && len(headings) > 0 {
		var lines []string
		lines = append(lines, "Estrutura:")
		for _, hRaw := range headings {
			if h, ok := hRaw.(map[string]any); ok {
				level := 1
				switch l := h["level"].(type) {
				case int:
					level = l
				case float64:
					level = int(l)
				case int64:
					level = int(l)
				}
				txt, _ := h["text"].(string)
				indent := ""
				if level > 1 {
					indent = strings.Repeat("  ", level-1)
				}
				lines = append(lines, fmt.Sprintf("%s- %s", indent, txt))
			}
		}
		out = append(out, strings.Join(lines, "\n"))
	}

	rawText, _ := fr["text"].(string)
	if rawText == "" {
		rawText = "(sem texto)"
	}
	out = append(out, "---\n"+rawText)

	if withLinks {
		if links, ok := fr["links"].([]any); ok && len(links) > 0 {
			var lines []string
			lines = append(lines, "---\nLinks:")
			for _, lRaw := range links {
				if l, ok := lRaw.(map[string]any); ok {
					href, _ := l["href"].(string)
					txt, _ := l["text"].(string)
					if txt == "" {
						txt = "(sem texto)"
					}
					lines = append(lines, fmt.Sprintf("- [%s](%s)", txt, href))
				}
			}
			out = append(out, strings.Join(lines, "\n"))
		}
	}

	return out
}

func formatContent(r map[string]any) string {
	framesRaw, hasFrames := r["frames"].([]any)
	if hasFrames {
		title, _ := r["title"].(string)
		if title == "" {
			title = "(sem título)"
		}
		u, _ := r["url"].(string)
		parts := []string{fmt.Sprintf("# %s — %s", title, u), ""}
		for _, frRaw := range framesRaw {
			if fr, ok := frRaw.(map[string]any); ok {
				frameId := 0
				switch fid := fr["frameId"].(type) {
				case int:
					frameId = fid
				case float64:
					frameId = int(fid)
				case int64:
					frameId = int(fid)
				}
				fURL, _ := fr["url"].(string)
				parts = append(parts, fmt.Sprintf("═══ Frame %d: %s ═══", frameId, fURL))
				parts = append(parts, sectionText(fr, frameId == 0 || len(framesRaw) <= 3)...)
			}
		}
		return strings.Join(parts, "\n\n")
	}

	var parts []string
	title := ""
	if meta, ok := r["meta"].(map[string]any); ok {
		title, _ = meta["title"].(string)
	}
	if title == "" {
		title, _ = r["title"].(string)
	}
	if title == "" {
		title = "(sem título)"
	}
	parts = append(parts, fmt.Sprintf("# %s", title))
	parts = append(parts, fmt.Sprintf("URL: %v", r["url"]))
	parts = append(parts, sectionText(r, true)...)
	return strings.Join(parts, "\n\n")
}
