package review

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// person.go places the state that belongs to one viewer (W1 D10): UI prefs,
// viewed files, the last look and quiz answers. A team of 1 and the owner of a
// team review keep today's files, so going from one to the other loses nothing.
// Everyone else gets their own copy under a people/<id> directory.

// PeopleDirName holds each teammate's own files, in the store and beside the
// prefs file.
const PeopleDirName = "people"

// personID names a person's directory: the first 16 hex characters of the
// SHA-256 of their login, lowercased, so any login is a safe file name and the
// case a header happens to use doesn't split one person in two.
func personID(login string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(login)))
	return hex.EncodeToString(sum[:8])
}

// ownsFiles reports whether person reads and writes today's files: nobody is
// named in a team of 1, and the owner of a team review is the host.
func (c *PrereviewController) ownsFiles(person string) bool {
	return person == "" || sameLogin(person, c.Owner)
}

// errHostOnly refuses a teammate an action that belongs to the host (see
// hostOnlyActions in actions_test.go).
var errHostOnly = errors.New("only the host can do this")

// hostOnly is the one gate on every host-only action.
func (c *PrereviewController) hostOnly(state PrereviewState) error {
	if !c.ownsFiles(state.Person) {
		return errHostOnly
	}
	return nil
}

// storeFile is the path of one of person's files in the store.
func (c *PrereviewController) storeFile(person, name string) string {
	if c.ownsFiles(person) {
		return filepath.Join(filepath.Dir(c.CSVPath), name)
	}
	return filepath.Join(c.peopleDir(), personID(person), name)
}

// peopleDir holds each teammate's store files.
func (c *PrereviewController) peopleDir() string {
	return filepath.Join(filepath.Dir(c.CSVPath), PeopleDirName)
}

// sameLogin reports whether two logins name one person. "" names nobody.
func sameLogin(a, b string) bool { return a != "" && strings.EqualFold(a, b) }

// prefsFile is person's UI prefs file, "" when durable prefs are off.
func (c *PrereviewController) prefsFile(person string) string {
	if c.UIPrefsPath == "" || c.ownsFiles(person) {
		return c.UIPrefsPath
	}
	return filepath.Join(filepath.Dir(c.UIPrefsPath), PeopleDirName, personID(person)+".json")
}

// applyPerson fits this tab's copy of the comments to its person (W1 D10):
// it drops the drafts someone else is writing, and marks the comments this
// person didn't make, whose cards then offer no Edit or Delete. Saving stays
// safe: persist keeps every row a tab never loaded. Needs the authors
// applyProcessed loads.
func (c *PrereviewController) applyPerson(state *PrereviewState) {
	if state.Person == "" {
		return // a team of 1: every comment is yours
	}
	state.Comments = slices.DeleteFunc(state.Comments, func(cm Comment) bool {
		return cm.Draft && !state.mine(cm)
	})
	for i := range state.Comments {
		state.Comments[i].NotMine = !state.mine(state.Comments[i])
	}
}

// Teammate reports whether this tab is a teammate's in a team review: then the
// page hides what only the host may change (hostOnly).
func (s PrereviewState) Teammate() bool { return s.Person != "" && !s.IsHost }

// PersonInitials is the toolbar's "Who you are" button: up to two letters from
// the login's parts ("sara.lee@acme.dev" is "SL").
func (s PrereviewState) PersonInitials() string {
	name, _, _ := strings.Cut(s.Person, "@")
	var out []rune
	for _, part := range strings.FieldsFunc(name, func(r rune) bool { return r == '.' || r == '-' || r == '_' || r == ' ' }) {
		if r := []rune(part); len(r) > 0 && len(out) < 2 {
			out = append(out, unicode.ToUpper(r[0]))
		}
	}
	return string(out)
}

// errNotYours refuses a change to someone else's comment in a team review.
var errNotYours = errors.New("only its author can change this comment")

// mine reports whether this tab's person made cm. Everyone's comment is theirs
// in a team of 1; one with no author predates the team review and is the
// owner's. Only the author may edit, move or delete a comment: an edited body
// would otherwise teach the author's profile words they never wrote.
func (s PrereviewState) mine(cm Comment) bool {
	return s.Person == "" || sameLogin(cmp.Or(cm.Author, s.TeamOwner), s.Person)
}
