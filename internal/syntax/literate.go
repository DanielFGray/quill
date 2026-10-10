package syntax

import "strings"

const (
	markdownProse = iota
	quillCode
	otherFence
	htmlComment
)

// literateSource blanks Markdown prose and Quill fence markers without moving
// any byte, so lexer positions still refer to the original file. Only the prose
// state recognizes openers, which keeps nested-looking text inside Markdown blocks inert.
func literateSource(name, source string) (string, []Diagnostic) {
	if !strings.HasSuffix(name, ".quill.md") {
		return source, nil
	}

	masked := []byte(source)
	if strings.HasPrefix(source, "\xef\xbb\xbf") {
		copy(masked[:3], "   ")
	}
	state := markdownProse
	fenceChar := byte(0)
	fenceLength := 0
	openPosition := Position{File: name, Line: 1, Column: 1}
	line := 1
	for start := 0; start < len(masked); line++ {
		end := start
		for end < len(masked) && masked[end] != '\n' {
			end++
		}
		lineEnd := end
		if lineEnd > start && masked[lineEnd-1] == '\r' {
			lineEnd--
		}
		body := masked[start:lineEnd]
		switch state {
		case markdownProse:
			if char, count, info, indent, ok := markdownFence(body); ok {
				blankBytes(masked, start, end)
				fenceChar, fenceLength = char, count
				if char == '`' && strings.TrimRight(info, " \t") == "quill" {
					state = quillCode
					openPosition = Position{File: name, Offset: start + indent, Line: line, Column: indent + 1}
				} else {
					state = otherFence
				}
			} else {
				lineText := string(body)
				blankBytes(masked, start, end)
				if commentStart := strings.Index(lineText, "<!--"); commentStart >= 0 {
					if strings.Index(lineText[commentStart+4:], "-->") < 0 {
						state = htmlComment
					}
				}
			}
		case quillCode:
			if markdownFenceClose(body, fenceChar, fenceLength) {
				blankBytes(masked, start, end)
				state = markdownProse
			}
		case otherFence:
			close := markdownFenceClose(body, fenceChar, fenceLength)
			blankBytes(masked, start, end)
			if close {
				state = markdownProse
			}
		case htmlComment:
			close := strings.Contains(string(body), "-->")
			blankBytes(masked, start, end)
			if close {
				state = markdownProse
			}
		}
		if end == len(masked) {
			break
		}
		start = end + 1
	}
	if state != quillCode {
		return string(masked), nil
	}
	token := Token{Kind: Invalid, Text: "```quill", Span: Span{Start: openPosition, End: openPosition}}
	diagnostic := located(name, source, token, "QuillFence", "this quill block is never closed")
	return string(masked), []Diagnostic{*diagnostic}
}

func markdownFence(line []byte) (byte, int, string, int, bool) {
	indent := 0
	for indent < len(line) && line[indent] == ' ' {
		indent++
	}
	if indent > 3 || indent == len(line) || (line[indent] != '`' && line[indent] != '~') {
		return 0, 0, "", 0, false
	}
	char := line[indent]
	end := indent
	for end < len(line) && line[end] == char {
		end++
	}
	count := end - indent
	if count < 3 {
		return 0, 0, "", 0, false
	}
	info := string(line[end:])
	if char == '`' && strings.Contains(info, "`") {
		return 0, 0, "", 0, false
	}
	return char, count, info, indent, true
}

func markdownFenceClose(line []byte, char byte, minimum int) bool {
	indent := 0
	for indent < len(line) && line[indent] == ' ' {
		indent++
	}
	if indent > 3 || indent == len(line) || line[indent] != char {
		return false
	}
	end := indent
	for end < len(line) && line[end] == char {
		end++
	}
	if end-indent < minimum {
		return false
	}
	for _, b := range line[end:] {
		if b != ' ' && b != '\t' {
			return false
		}
	}
	return true
}

func blankBytes(source []byte, start, end int) {
	for i := start; i < end; i++ {
		if source[i] != '\r' {
			source[i] = ' '
		}
	}
}
