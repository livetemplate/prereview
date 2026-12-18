package main

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

// TestReadmeMatchesLandingPage keeps README.md and the landing page
// (site/index.html) saying the same thing. The README opens with the page's
// sections, in the page's order, and carries every heading, paragraph, list
// item, caption, table cell, tab label and command of the page word for word. Markup is
// ignored: bold, code ticks, links and curly quotes. The README goes on with
// reference sections the page doesn't have.
func TestReadmeMatchesLandingPage(t *testing.T) {
	page, err := os.ReadFile("site/index.html")
	if err != nil {
		t.Fatal(err)
	}
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := html.Parse(strings.NewReader(string(page)))
	if err != nil {
		t.Fatal(err)
	}

	var headings, texts, images []string
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "nav", "footer", "script", "style", "head":
				return
			case "span":
				if strings.Contains(attr(n, "class"), "who") {
					texts = append(texts, nodeText(n)) // "You" or "Agent": the README's Who column
					return
				}
			case "img":
				// pages.yml copies docs/*.gif to the page's img/.
				if src, ok := strings.CutPrefix(attr(n, "src"), "img/"); ok {
					images = append(images, "docs/"+src)
				}
				return
			case "h2":
				headings = append(headings, nodeText(n))
				return
			case "h1", "h3", "p", "figcaption", "td", "th", "pre", "label", "summary":
				texts = append(texts, nodeText(n))
				return
			case "li":
				// A stop holds its h3 and a description: check each.
				var rest strings.Builder
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					if c.Type == html.ElementNode && (c.Data == "h3" || c.Data == "span") {
						walk(c)
						continue
					}
					rest.WriteString(nodeText(c))
				}
				texts = append(texts, rest.String())
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	// The README's first sections are the page's, in its order.
	var readmeHeadings []string
	for _, line := range strings.Split(string(readme), "\n") {
		if h, ok := strings.CutPrefix(line, "## "); ok {
			readmeHeadings = append(readmeHeadings, h)
		}
	}
	if len(readmeHeadings) < len(headings) || strings.Join(readmeHeadings[:len(headings)], "|") != strings.Join(headings, "|") {
		t.Errorf("README's first sections = %q, want the landing page's %q", readmeHeadings, headings)
	}

	for _, src := range images {
		if !strings.Contains(string(readme), src) {
			t.Errorf("the landing page shows %s, and README.md does not", src)
		}
	}

	body := normalizeMarkdown(string(readme))
	for _, txt := range texts {
		// Table pipes are stripped from the README, so from the page's text too.
		if want := normalizeText(strings.ReplaceAll(txt, "|", " ")); want != "" && !strings.Contains(body, want) {
			t.Errorf("the landing page says %q, and README.md does not", want)
		}
	}
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func nodeText(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && c.Data == "br" {
			b.WriteString(" ")
			continue
		}
		b.WriteString(nodeText(c))
	}
	return b.String()
}

var (
	mdLink  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	mdMarks = strings.NewReplacer("**", "", "`", "", "|", " ")
	quotes  = strings.NewReplacer("“", `"`, "”", `"`, "‘", "'", "’", "'")
)

func normalizeText(s string) string {
	return strings.Join(strings.Fields(quotes.Replace(s)), " ")
}

func normalizeMarkdown(s string) string {
	return normalizeText(mdMarks.Replace(mdLink.ReplaceAllString(s, "$1")))
}
