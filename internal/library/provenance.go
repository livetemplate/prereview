package library

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// provenance.go decides which reviewer signals teach the personal profile
// (W1 D11, D12): only the owner's, and only ones made in prereview. Others'
// signals stay in the store, tagged with their author, for the team profile.

// Evidence sources (HLD H6). W1 writes local and remote-doc; platform is W3's.
const (
	SourceLocal     = "local"
	SourcePlatform  = "platform"
	SourceRemoteDoc = "remote-doc"
)

// Store sidecars the gates read. review aliases them.
const (
	// PeopleFile records each comment's author and, for an imported one, its
	// source: {"id","person"} or {"id","source"}.
	PeopleFile = "people.jsonl"
	// TeamFile records the owner of the store's last team review. A store
	// that was never shared has none.
	TeamFile = "team.json"
)

// ReenqueueNote is the reviewer reply prereview writes when the reviewer
// re-queues a comment the agent answered (D13). prereview wrote it, so it is
// never a reviewer signal.
const ReenqueueNote = "Re-enqueued — please redo this."

// PeopleRecord is one line of people.jsonl.
type PeopleRecord struct {
	ID     string `json:"id"`
	Person string `json:"person,omitempty"`
	Source string `json:"source,omitempty"`
}

// teamRecord is team.json.
type teamRecord struct {
	Owner string `json:"owner"`
}

// WriteStoreOwner records who owns a team review of this store, "" when the
// host has no login: then nothing anyone made in it teaches a profile.
func WriteStoreOwner(store, owner string) error {
	b, err := json.Marshal(teamRecord{Owner: owner})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(store, 0o755); err != nil {
		return err
	}
	return WriteFileAtomic(filepath.Join(store, TeamFile), append(b, '\n'), 0o644)
}

// StoreOwner is the owner of the store's last team review, "" for none.
func StoreOwner(store string) string {
	var t teamRecord
	if b, err := os.ReadFile(filepath.Join(store, TeamFile)); err == nil {
		_ = json.Unmarshal(b, &t)
	}
	return t.Owner
}

// provenance is a store's people.jsonl, read once: each comment's author and
// source, and the owner whose profile may learn from it.
type provenance struct {
	owner   string
	authors map[string]string
	sources map[string]string
}

// CommentAuthors reads a store's people.jsonl: each comment's author and,
// for an imported one, its source. The first record of an id stands: who made a
// comment never changes, and restoring a deleted one appends its record again.
func CommentAuthors(store string) (authors, sources map[string]string) {
	authors, sources = map[string]string{}, map[string]string{}
	eachLine(filepath.Join(store, PeopleFile), func(b []byte) {
		var r PeopleRecord
		if json.Unmarshal(b, &r) != nil || r.ID == "" {
			return
		}
		if _, seen := authors[r.ID]; !seen && r.Person != "" {
			authors[r.ID] = r.Person
		}
		if _, seen := sources[r.ID]; !seen && r.Source != "" {
			sources[r.ID] = r.Source
		}
	})
	return authors, sources
}

func readProvenance(store string) provenance {
	p := provenance{owner: StoreOwner(store)}
	p.authors, p.sources = CommentAuthors(store)
	// A store from before sources: the import ledger is what said a comment
	// came from a remote doc.
	for id := range Imports(store) {
		if _, ok := p.sources[id]; !ok {
			p.sources[id] = SourceRemoteDoc
		}
	}
	return p
}

// source is where comment id came from: local unless recorded otherwise.
func (p provenance) source(id string) string {
	if s := p.sources[id]; s != "" {
		return s
	}
	return SourceLocal
}

// teaches reports whether a signal by author teaches the owner's profile: one
// with no author was made in a team of 1, by the host.
func (p provenance) teaches(author string) bool {
	return author == "" || p.owner != "" && strings.EqualFold(author, p.owner)
}
