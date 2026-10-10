package inspect

import (
	"fmt"
	"strings"
)

// Render formats diagnostics with their source lines and carets.
func Render(diagnostics []Diagnostic, files []SourceFile) string {
	sources := make(map[string]string, len(files))
	for _, file := range files {
		sources[file.Name] = file.Source
	}
	blocks := make([]string, 0, len(diagnostics))
	for _, diagnostic := range diagnostics {
		block := fmt.Sprintf("%s:%d:%d: %s", diagnostic.File, diagnostic.Span.Start.Line, diagnostic.Span.Start.Col, diagnostic.Message)
		source, ok := sources[diagnostic.File]
		// A diagnostic in the core or the prelude carries its source, since that
		// file is not among the user's.
		if diagnostic.Source != "" {
			source, ok = diagnostic.Source, true
		}
		if !ok {
			blocks = append(blocks, block)
			continue
		}
		lines := strings.Split(source, "\n")
		line := diagnostic.Span.Start.Line
		if line < 1 || line > len(lines) {
			blocks = append(blocks, block)
			continue
		}
		runes := []rune(lines[line-1])
		start := min(max(diagnostic.Span.Start.Col-1, 0), len(runes))
		end := len(runes)
		if diagnostic.Span.End.Line == line {
			end = min(max(diagnostic.Span.End.Col-1, start), len(runes))
		}
		prefix := expandTabs(string(runes[:start]))
		selected := expandTabs(string(runes[start:end]))
		width := len([]rune(selected))
		if width < 1 {
			width = 1
		}
		block += fmt.Sprintf("\n%s\n%s%s", expandTabs(lines[line-1]), strings.Repeat(" ", len([]rune(prefix))), strings.Repeat("^", width))
		blocks = append(blocks, block)
	}
	return strings.Join(blocks, "\n\n")
}

func expandTabs(source string) string {
	return strings.ReplaceAll(source, "\t", "    ")
}
