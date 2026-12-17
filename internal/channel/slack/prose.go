package slack

import (
	"regexp"
	"strings"
)

/*
Which part of an answer is the agent's own prose.

When in doubt it is not: a mention that was meant and is shown as text costs a
second look, and one that was quoted and acts calls people over nothing.
*/

// listMarkers is what may come before a quote or a fence on its line.
var listMarkers = regexp.MustCompile(`^\s*(?:(?:[-*+•]|\d{1,9}[.)])\s+)*`)

type proseLine struct {
	text  string
	prose bool
}

// replaceProse is ReplaceAllStringFunc on the parts of text that are neither
// code nor a quote.
func replaceProse(text string, pattern *regexp.Regexp, with func(string) string) string {
	var out []string
	var paragraph []proseLine
	flush := func() {
		out = append(out, replaceInParagraph(paragraph, pattern, with)...)
		paragraph = nil
	}
	var reader proseReader
	for _, line := range strings.Split(text, "\n") {
		prose, boundary := reader.read(line)
		if boundary {
			flush()
			out = append(out, line)
			continue
		}
		paragraph = append(paragraph, proseLine{text: line, prose: prose})
	}
	flush()
	return strings.Join(out, "\n")
}

// proseReader follows the fences and the quotes from one line to the next.
type proseReader struct {
	fence string // what opened the fence this is inside
	drawn bool   // whether outcome draws this line inside a fence
	quote bool   // a quote runs to the end of its paragraph
	rest  bool   // Slack's >>> quotes everything after it
}

// read answers whether a line is prose, and whether it is a boundary: a line
// that ends a paragraph and holds no prose.
func (r *proseReader) read(line string) (prose, boundary bool) {
	if strings.HasPrefix(strings.TrimSpace(line), "```") {
		r.drawn = !r.drawn
	}
	content := line[len(listMarkers.FindString(line)):]
	mark := fenceMark(content)
	switch {
	case r.fence != "":
		// Closed by the same mark, at least as long, alone on its line.
		if strings.HasPrefix(mark, r.fence) && strings.TrimSpace(content) == mark {
			r.fence = ""
		}
		return false, true
	case mark != "":
		r.fence = mark
		return false, true
	case strings.TrimSpace(line) == "":
		r.quote = false
		return false, true
	case strings.HasPrefix(content, ">>>"):
		r.rest = true
	case strings.HasPrefix(content, ">"):
		r.quote = true
	}
	return !r.drawn && !r.quote && !r.rest && !indented(line), false
}

// fenceMark is the run of ``` or ~~~ a line opens with, or nothing.
func fenceMark(content string) string {
	for _, char := range []string{"`", "~"} {
		if run := content[:len(content)-len(strings.TrimLeft(content, char))]; len(run) >= 3 {
			return run
		}
	}
	return ""
}

// indented is Markdown's other code block.
func indented(line string) bool {
	lead := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
	return len(lead) >= 4 || strings.Contains(lead, "\t")
}

// replaceInParagraph leaves alone the lines that are not prose and the code
// spans, which may run from one line to the next.
func replaceInParagraph(lines []proseLine, pattern *regexp.Regexp, with func(string) string) []string {
	texts := make([]string, len(lines))
	for i, line := range lines {
		texts[i] = line.text
	}
	code := codeSpans(strings.Join(texts, "\n"))
	start := 0
	for i, line := range lines {
		if line.prose {
			texts[i] = replaceOutside(line.text, code[start:start+len(line.text)], pattern, with)
		}
		start += len(line.text) + 1
	}
	return texts
}

func replaceOutside(line string, code []bool, pattern *regexp.Regexp, with func(string) string) string {
	var out strings.Builder
	last := 0
	for _, at := range pattern.FindAllStringIndex(line, -1) {
		if code[at[0]] {
			continue
		}
		out.WriteString(line[last:at[0]])
		out.WriteString(with(line[at[0]:at[1]]))
		last = at[1]
	}
	out.WriteString(line[last:])
	return out.String()
}

// codeSpans marks the bytes of a paragraph inside backticks. A span closes at
// a run as long as the one that opened it; one that never closes takes the
// rest, where Markdown and Slack do not agree on what it is.
func codeSpans(text string) []bool {
	code := make([]bool, len(text))
	for i := 0; i < len(text); {
		run := backticks(text[i:])
		if run == 0 {
			i++
			continue
		}
		end := len(text)
		for j := i + run; j < len(text); {
			closing := backticks(text[j:])
			if closing == run {
				end = j + run
				break
			}
			j += max(closing, 1)
		}
		for j := i; j < end; j++ {
			code[j] = true
		}
		i = end
	}
	return code
}

func backticks(text string) int { return len(text) - len(strings.TrimLeft(text, "`")) }
