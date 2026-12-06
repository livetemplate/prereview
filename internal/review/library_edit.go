package review

import (
	"bytes"
	"net/url"
	"os"
	"unicode/utf8"

	"github.com/livetemplate/prereview/internal/bench"
	"github.com/livetemplate/prereview/internal/checks"
)

// The kinds of Library row that have a file to edit (#304). A link to
// /_library-edit names a kind and the row's id, never a path, so the route can
// only open a file the Library itself lists.
const (
	LibEditCheck  = "check"  // a rule file you own, by check id
	LibEditSkill  = "skill"  // a generated skill's SKILL.md, by skill id
	LibEditImport = "import" // an imported skill's SKILL.md, by name
	LibEditBench  = "bench"  // a benchmark's definition, by benchmark id
)

// LibraryEditTarget is the file behind a Library row, or false when the Library
// lists no such row or the editor cannot hold its file.
func (c *PrereviewController) LibraryEditTarget(kind, id string) (string, bool) {
	var path string
	switch kind {
	case LibEditCheck:
		if r := c.rulesByID()[id]; r != nil && r.Source != checks.SourceLearned {
			path = r.Path
		}
	case LibEditSkill:
		for _, s := range c.lastSkillReport().Skills {
			if s.ID == id {
				path = s.Source
			}
		}
	case LibEditImport:
		for _, ir := range c.lastSkillReport().Imports {
			if ir.Name == id {
				path = ir.Path
			}
		}
	case LibEditBench:
		if id != "" && c.LibraryDir != "" {
			path = bench.DefPath(c.LibraryDir, id)
		}
	}
	if path == "" || !editorHolds(path) {
		return "", false
	}
	return path, true
}

// editorHolds reports whether Editing mode can open path and save it: a regular
// text file of at most MaxEditBytes that this process may write.
func editorHolds(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > MaxEditBytes {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return false
	}
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

// libraryEditURL is a row's Edit link, or "" when the editor cannot hold its file.
func libraryEditURL(kind, id, path string) string {
	if id == "" || path == "" || !editorHolds(path) {
		return ""
	}
	return "/_library-edit?" + url.Values{"kind": {kind}, "id": {id}}.Encode()
}
