package mcp

import "strings"

// SanitizeToolName rewrites a tool name to match ^[a-zA-Z0-9_-]+$,
// which OpenAI / Google / Azure require for tools[].name.
func SanitizeToolName(name string) string {
	if name == "" {
		return "tool"
	}
	var b strings.Builder
	b.Grow(len(name))
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
			b.WriteByte(c)
		default:
			b.WriteByte('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "tool"
	}
	return out
}
