package review

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/livetemplate/livetemplate"
)

// With no settings.yml a team of 1 shows the welcome card and a team review
// doesn't. Save writes the login and identities; Skip writes a file with no
// login. Either way the card stays gone.
func TestSettings_Welcome(t *testing.T) {
	c, _, _ := newStreamController(t)
	c.SettingsPath = filepath.Join(t.TempDir(), OwnSettingsFileName)
	mount := func() PrereviewState {
		t.Helper()
		st, err := c.Mount(PrereviewState{ExternalMode: true}, livetemplate.NewContext(context.TODO(), "mount", nil))
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	if !mount().ShowWelcome {
		t.Fatal("a team of 1 with no settings: no welcome card")
	}
	c.People = hostedBy("ravi")
	if mount().ShowWelcome {
		t.Fatal("a team review showed the welcome card; it would write the host's settings")
	}
	c.People = nil

	st, err := c.SaveWelcome(mount(), livetemplate.NewContext(context.TODO(), "saveWelcome",
		map[string]interface{}{"login": " ravi ", "identities": "ravi@acme.dev\nRavi@acme.dev, ravi@gmail.com\n"}))
	if err != nil || st.ShowWelcome {
		t.Fatalf("Save: %v, card %v", err, st.ShowWelcome)
	}
	s, exists, err := LoadOwnSettings(c.SettingsPath)
	if err != nil || !exists || s.Login != "ravi" || !slices.Equal(s.Identities, []string{"ravi@acme.dev", "ravi@gmail.com"}) {
		t.Fatalf("saved %+v (exists %v, %v)", s, exists, err)
	}
	if mount().ShowWelcome {
		t.Fatal("the card came back after Save")
	}

	if err := os.Remove(c.SettingsPath); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SkipWelcome(mount(), nil); err != nil {
		t.Fatal(err)
	}
	if s, exists, _ := LoadOwnSettings(c.SettingsPath); !exists || s.Login != "" {
		t.Fatalf("Skip: %+v exists %v, want a file with no login", s, exists)
	}
	if mount().ShowWelcome {
		t.Fatal("the card came back after Skip")
	}
}
