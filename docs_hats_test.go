package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// codeHats are the hat pages for readers who work with code. Every other hat
// page is a plain one: its reader works on a folder of documents.
var codeHats = map[string]bool{"docs/hats/engineer.md": true, "docs/hats/engineering-manager.md": true}

// gitWords must not appear on a plain hat page: its reader meets none of them.
var gitWords = regexp.MustCompile(`(?i)\b(git|commits?|branch(es)?|repositor(y|ies)|repos?|pull requests?|diffs?|worktrees?|merges?)\b`)

var (
	hatLink   = regexp.MustCompile(`https://github\.com/livetemplate/handcar/blob/main/(docs/hats/[a-z-]+\.md)`)
	hatReadme = regexp.MustCompile(`\]\((docs/hats/[a-z-]+\.md)\)`)
	mdImage   = regexp.MustCompile(`!\[[^\]]*\]\(([^)]+)\)`)
)

// TestHatPages keeps the hat pages (docs/hats) in step with the landing
// page's tabs: every tab links to a page that exists, the README links to the
// same pages, each page points at the setup doc and shows only images that
// exist, and a plain hat page uses no git word.
func TestHatPages(t *testing.T) {
	page, err := os.ReadFile("site/index.html")
	if err != nil {
		t.Fatal(err)
	}
	readme, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	var linked []string
	for _, m := range hatLink.FindAllStringSubmatch(string(page), -1) {
		linked = append(linked, m[1])
	}
	if tabs := strings.Count(string(page), `class="hat-panel"`); tabs == 0 || tabs != len(linked) {
		t.Fatalf("the landing page has %d hat panels and links to %d hat pages", tabs, len(linked))
	}
	var inReadme []string
	for _, m := range hatReadme.FindAllStringSubmatch(string(readme), -1) {
		inReadme = append(inReadme, m[1])
	}
	if strings.Join(inReadme, " ") != strings.Join(linked, " ") {
		t.Errorf("README.md links to hat pages %q, the landing page to %q", inReadme, linked)
	}
	onDisk, err := filepath.Glob("docs/hats/*.md")
	if err != nil {
		t.Fatal(err)
	}
	if len(onDisk) != len(linked) {
		t.Errorf("docs/hats holds %q, and the landing page links to %q", onDisk, linked)
	}

	for _, path := range linked {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Errorf("the landing page links to %s: %v", path, err)
			continue
		}
		doc := string(b)
		if !strings.Contains(doc, "docs/agent-setup.md") {
			t.Errorf("%s does not say how to install: it never names docs/agent-setup.md", path)
		}
		for _, m := range mdImage.FindAllStringSubmatch(doc, -1) {
			if _, err := os.Stat(filepath.Join(filepath.Dir(path), m[1])); err != nil {
				t.Errorf("%s shows %s: %v", path, m[1], err)
			}
		}
		if codeHats[path] {
			continue
		}
		for i, line := range strings.Split(doc, "\n") {
			if w := gitWords.FindString(line); w != "" {
				t.Errorf("%s:%d uses %q, a word its reader does not know: %s", path, i+1, w, line)
			}
		}
	}
}
