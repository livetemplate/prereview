package review

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"slices"
	"strings"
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

// errHostOnly refuses a teammate's change to a host setting: the settings that
// decide what the host's machine runs or learns (withHostSettings).
var errHostOnly = errors.New("only the host can change this setting")

// hostOnly is the one gate on every action that changes a host setting.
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

// dropOthersDrafts removes the drafts someone else is writing from this tab's
// copy (W1 D10). A draft with no author predates the team review and belongs to
// the owner. Saving stays safe: persist keeps every row a tab never loaded.
func (c *PrereviewController) dropOthersDrafts(state *PrereviewState) {
	if state.Person == "" {
		return // a team of 1: every draft is yours
	}
	state.Comments = slices.DeleteFunc(state.Comments, func(cm Comment) bool {
		return cm.Draft && !sameLogin(cmp.Or(cm.Author, c.Owner), state.Person)
	})
}
