package update

import (
	"strings"
	"unicode"
)

// Show at most two short plain-text changes. The public release body is
// untrusted Markdown. Never use its text as a command, URL or format string.
func releaseNotes(body string) (out [2]string) {
	fenced := false
	count := 0
	plain := strings.NewReplacer("**", "", "`", "", "__", "")
	for line := range strings.SplitSeq(body[:min(len(body), 16<<10)], "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			fenced = !fenced
			continue
		}
		if fenced || line == "" || strings.HasPrefix(line, "#") ||
			strings.ContainsAny(line, "<>[]|") || strings.Contains(line, "://") {
			continue
		}
		for _, marker := range []string{"- ", "* ", "+ ", "• "} {
			line = strings.TrimPrefix(line, marker)
		}
		line = plain.Replace(line)
		line = strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) {
				return ' '
			}
			if !unicode.IsPrint(r) {
				return -1
			}
			return r
		}, line)
		line = strings.Join(strings.Fields(line), " ")
		if strings.Trim(line, "-_* ") == "" {
			continue
		}
		runes := []rune(line)
		if len(runes) > 96 {
			line = string(runes[:95]) + "…"
		}
		out[count] = line
		count++
		if count == len(out) {
			break
		}
	}
	return out
}
