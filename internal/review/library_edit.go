package review

import (
	"errors"
	"net/url"
	"os"
	"sync/atomic"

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

// LibraryLinkParam is the query parameter that carries the Library's link key.
const LibraryLinkParam = "k"

// libraryLinkKey is a per-launch secret the Library page puts in its links to
// the /_library-* routes, which start servers, hand out the learnings or write
// them. The routes take it as proof that the link came from this page.
var libraryLinkKey atomic.Pointer[string]

// SetLibraryLinkKey sets the key, once at launch.
func SetLibraryLinkKey(key string) { libraryLinkKey.Store(&key) }

// LibraryLinkKey is the key, or "" when none is set.
func LibraryLinkKey() string {
	if k := libraryLinkKey.Load(); k != nil {
		return *k
	}
	return ""
}

// LibKey is the link key, for the templates.
func (s PrereviewState) LibKey() string { return LibraryLinkKey() }

// ErrNoLibraryRow is LibraryEditTarget's answer for a row the Library does not list.
var ErrNoLibraryRow = errors.New("the Library lists no such file to edit")

// LibraryEditTarget is the file behind a Library row, and its key in the
// library's own review ("" for a file outside the library folder). It is an
// error when the Library lists no such row, or the editor cannot hold the file.
func (c *PrereviewController) LibraryEditTarget(kind, id string) (path, key string, err error) {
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
		// DefPath takes only an id of the form the Benchmarks tab lists, and the
		// file must be there: that is what the tab shows.
		if id != "" && c.LibraryDir != "" {
			path = bench.DefPath(c.LibraryDir, id)
		}
	}
	if path == "" || !editableSize(path) {
		return "", "", ErrNoLibraryRow
	}
	data, rerr := os.ReadFile(path)
	if rerr != nil || !editableText(data) {
		return "", "", errors.New("prereview's editor cannot hold this file: it is over 1 MB or it is not text")
	}
	f, werr := os.OpenFile(path, os.O_WRONLY, 0)
	if werr != nil {
		return "", "", errors.New("prereview cannot write this file")
	}
	f.Close()
	return path, c.libraryKey(path), nil
}

// editableSize is the cheap half of "the editor can hold this file": a regular
// file of at most MaxEditBytes. The rows ask this on every render; the route
// reads the file (editableText) only on a click.
func editableSize(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Size() <= MaxEditBytes
}

// libraryEditURL is a row's Edit link, or "" when its file is not one the
// editor could hold.
func libraryEditURL(kind, id, path string) string {
	if id == "" || path == "" || !editableSize(path) {
		return ""
	}
	return "/_library-edit?" + url.Values{"kind": {kind}, "id": {id}, LibraryLinkParam: {LibraryLinkKey()}}.Encode()
}
