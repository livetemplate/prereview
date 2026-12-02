package review

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/livetemplate/livetemplate"
	"github.com/livetemplate/prereview/internal/library"
	"gopkg.in/yaml.v3"
)

// settings.go keeps your own settings.yml (W1 D16): who you are, written by the
// welcome card the first time a review opens in a browser. It sits beside the
// UI prefs file, never in a repo, because whose profile learns must not be a
// repo's choice (HLD H9).

// OwnSettingsFileName is your own settings file, beside the UI prefs file.
const OwnSettingsFileName = "settings.yml"

// OwnSettings is your own settings.yml.
type OwnSettings struct {
	// Login is your platform login: the owner of your personal taste profile.
	Login string `yaml:"login,omitempty"`
	// Identities are the names you sign in as (an email, a tailnet login). In a
	// team review, a request named with any of them is you, the owner.
	Identities []string `yaml:"identities,omitempty"`
}

// OwnSettingsPath is the settings file beside prefsPath, "" when durable prefs
// are off (then nothing is saved and the welcome card never shows).
func OwnSettingsPath(prefsPath string) string {
	if prefsPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(prefsPath), OwnSettingsFileName)
}

// LoadOwnSettings reads your settings. exists is false when there is no file
// yet, which is what makes the welcome card show.
func LoadOwnSettings(path string) (s OwnSettings, exists bool, err error) {
	if path == "" {
		return s, false, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, false, nil
	}
	if err != nil {
		return s, false, err
	}
	if err := yaml.Unmarshal(data, &s); err != nil {
		return OwnSettings{}, true, fmt.Errorf("%s: %w", path, err)
	}
	s.Login = strings.TrimSpace(s.Login)
	s.Identities = cleanIdentities(s.Identities)
	return s, true, nil
}

// SaveOwnSettings writes your settings atomically.
func SaveOwnSettings(path string, s OwnSettings) error {
	data, err := yaml.Marshal(s)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return library.WriteFileAtomic(path, data, 0o644)
}

// cleanIdentities trims each name, drops blanks and repeats (without regard to
// case), and keeps the order you gave.
func cleanIdentities(in []string) []string {
	var out []string
	for _, id := range in {
		id = strings.TrimSpace(id)
		if id != "" && !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, id) }) {
			out = append(out, id)
		}
	}
	return out
}

// welcomeDue reports whether this tab shows the welcome card: a team of 1 (so
// whoever reaches the page is the host) with no settings file yet.
func (c *PrereviewController) welcomeDue() bool {
	if c.People != nil || c.SettingsPath == "" {
		return false
	}
	_, err := os.Stat(c.SettingsPath)
	return errors.Is(err, os.ErrNotExist)
}

// SaveWelcome saves the welcome card's answers to your settings.
func (c *PrereviewController) SaveWelcome(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	if err := c.hostOnly(state); err != nil {
		return state, err
	}
	s := OwnSettings{
		Login:      strings.TrimSpace(ctx.GetString("login")),
		Identities: cleanIdentities(strings.FieldsFunc(ctx.GetString("identities"), func(r rune) bool { return r == '\n' || r == ',' })),
	}
	return c.saveWelcome(state, s)
}

// SkipWelcome saves settings with no login, so the card doesn't come back. A
// team of 1 then stays exactly as it was.
func (c *PrereviewController) SkipWelcome(state PrereviewState, ctx *livetemplate.Context) (PrereviewState, error) {
	if err := c.hostOnly(state); err != nil {
		return state, err
	}
	return c.saveWelcome(state, OwnSettings{})
}

func (c *PrereviewController) saveWelcome(state PrereviewState, s OwnSettings) (PrereviewState, error) {
	if c.SettingsPath == "" {
		return state, errors.New("welcome: no settings file to save to")
	}
	if err := SaveOwnSettings(c.SettingsPath, s); err != nil {
		return state, fmt.Errorf("welcome: %w", err)
	}
	state.ShowWelcome = false
	return state, nil
}
