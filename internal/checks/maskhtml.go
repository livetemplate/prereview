package checks

import (
	"strings"
	"unicode"
)

// maskHTML blanks a Markdown file's raw HTML for the prose checks (#298): every
// tag and comment from `<` to `>`, and everything inside <pre>, <code>,
// <script>, <style> and <textarea>, across lines. The text between other tags
// stays, so a page laid out in HTML is checked as prose. Runes become spaces,
// so columns hold.
//
// It returns where a sentence must end, as {line, column}: where a
// block-level element closes (`</div>`, `</p>`, `</li>`, …), and at the end of
// a line that ends in a closing tag. So a label with no full stop, such as
// `<div class="k">htmx</div>`, or a stack of one-line link cards, doesn't run
// into the next sentence.
//
// Only a real element name counts as a tag, and it must close within
// maxTagLines lines, so prose such as "x <y and z" is left alone.
func maskHTML(lines [][]rune) (breaks [][2]int) {
	const maxTagLines = 8
	raw := "" // the element whose contents are being blanked
	lastClose := [2]int{-1, -1}
	for li := 0; li < len(lines); li++ {
		l := lines[li]
		for i := 0; i < len(l); i++ {
			if raw != "" {
				if l[i] == '<' && closesRaw(l[i:], raw) {
					raw = ""
					i-- // re-read the closing tag as a tag
					continue
				}
				l[i] = ' '
				continue
			}
			if l[i] != '<' {
				continue
			}
			endL, endC, ok := tagEnd(lines, li, i, maxTagLines)
			if !ok {
				continue
			}
			name, closing := tagName(l[i+1:])
			blankSpan(lines, li, i, endL, endC)
			switch {
			case closing && blockClose[name]:
				breaks = append(breaks, [2]int{li, i})
			case !closing && rawElems[name]:
				raw = name
			}
			if closing {
				lastClose = [2]int{endL, endC}
			}
			li, i = endL, endC
			l = lines[li]
		}
		if raw == "" && lastClose[0] == li && strings.TrimSpace(string(l[lastClose[1]+1:])) == "" {
			breaks = append(breaks, [2]int{li, len(l)})
		}
	}
	return breaks
}

// tagEnd finds the `>` that ends the tag or comment opening at lines[li][i]:
// a comment ends at `-->`; a tag must name a known element. ok is false when
// it isn't a tag or doesn't close within max lines.
func tagEnd(lines [][]rune, li, i, max int) (endL, endC int, ok bool) {
	l := lines[li]
	rest := string(l[i:])
	if strings.HasPrefix(rest, "<!--") {
		for j := li; j < len(lines) && j < li+max*4; j++ {
			from := 0
			if j == li {
				from = i + 4
			}
			for k := from; k+2 < len(lines[j]); k++ {
				if lines[j][k] == '-' && lines[j][k+1] == '-' && lines[j][k+2] == '>' {
					return j, k + 2, true
				}
			}
		}
		return 0, 0, false
	}
	name, _ := tagName(l[i+1:])
	if !htmlElems[name] {
		return 0, 0, false
	}
	quote := rune(0)
	for j := li; j < len(lines) && j < li+max; j++ {
		from := 0
		if j == li {
			from = i + 1
		}
		for k := from; k < len(lines[j]); k++ {
			switch c := lines[j][k]; {
			case quote != 0:
				if c == quote {
					quote = 0
				}
			case c == '"' || c == '\'':
				quote = c
			case c == '>':
				return j, k, true
			}
		}
	}
	return 0, 0, false
}

// tagName reads the element name after `<` (or `</`), lowercased.
func tagName(after []rune) (name string, closing bool) {
	if len(after) > 0 && after[0] == '/' {
		closing, after = true, after[1:]
	}
	n := 0
	for n < len(after) && (unicode.IsLetter(after[n]) || unicode.IsDigit(after[n]) || after[n] == '-') {
		n++
	}
	return strings.ToLower(string(after[:n])), closing
}

// closesRaw reports whether at starts with the closing tag of raw.
func closesRaw(at []rune, raw string) bool {
	name, closing := tagName(at[1:])
	return closing && name == raw
}

// blankSpan blanks from (li, i) through (endL, endC) inclusive.
func blankSpan(lines [][]rune, li, i, endL, endC int) {
	for j := li; j <= endL; j++ {
		from, to := 0, len(lines[j])
		if j == li {
			from = i
		}
		if j == endL {
			to = endC + 1
		}
		for k := from; k < to && k < len(lines[j]); k++ {
			lines[j][k] = ' '
		}
	}
}

// rawElems hold code or other non-prose: their contents are blanked.
var rawElems = set("pre", "code", "script", "style", "textarea", "kbd", "samp", "svg")

// blockClose are the elements whose closing tag ends a sentence. Inline ones
// (a, span, button) are left out: a link mid-sentence must not split it.
var blockClose = set("div", "p", "li", "dt", "dd", "h1", "h2", "h3", "h4", "h5", "h6",
	"td", "th", "tr", "section", "article", "header", "footer", "nav", "aside",
	"main", "blockquote", "figcaption", "summary", "details", "caption")

// htmlElems are the names that make `<name` a tag.
var htmlElems = set("a", "abbr", "address", "article", "aside", "audio", "b", "bdi", "bdo",
	"blockquote", "br", "button", "canvas", "caption", "cite", "code", "col", "colgroup",
	"data", "dd", "del", "details", "dfn", "dialog", "div", "dl", "dt", "em", "embed",
	"fieldset", "figcaption", "figure", "footer", "form", "h1", "h2", "h3", "h4", "h5", "h6",
	"header", "hr", "i", "iframe", "img", "input", "ins", "kbd", "label", "legend", "li",
	"link", "main", "mark", "meta", "nav", "noscript", "object", "ol", "optgroup", "option",
	"output", "p", "picture", "pre", "q", "rect", "path", "circle", "line", "polyline",
	"polygon", "g", "s", "samp", "script", "section", "select", "small", "source", "span",
	"strong", "style", "sub", "summary", "sup", "svg", "table", "tbody", "td", "template",
	"textarea", "tfoot", "th", "thead", "time", "title", "tr", "track", "u", "ul", "var",
	"video", "wbr", "center", "font", "big", "tt", "strike")

func set(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}
