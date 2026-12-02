package main

import (
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/livetemplate/prereview/internal/review"
)

// A teammate's page shows no control for a host-only action, and none of the
// host's own controls (the Library, ending the session) or Edit and Delete on
// someone else's comment. The host's page, the same state otherwise, shows
// them, so the test can see what it looks for.
func TestTemplate_TeammateSeesNoHostControls(t *testing.T) {
	page := func(person string, host bool) string {
		st := goBase()
		st.AgentMode = true
		st.Person, st.IsHost, st.TeamOwner = person, host, "ravi"
		st.Comments = []review.Comment{{ID: "c1", File: "app.go", FromLine: 2, ToLine: 2, Side: "new",
			Body: "ravi's note", Created: time.Unix(0, 0), Author: "ravi", NotMine: !host}}
		return renderInitial(t, st)
	}
	sara, ravi := page("sara", false), page("ravi", true)

	for _, action := range review.HostOnlyActions {
		name := `name="` + string(unicode.ToLower(rune(action[0]))) + action[1:] + `"`
		if strings.Contains(sara, name) {
			t.Errorf("a teammate's page offers %s", name)
		}
	}
	for _, control := range []string{`name="toggleLibrary"`, `commandfor="confirm-end-session"`, `name="editComment"`, `commandfor="confirm-delete-c1"`} {
		if strings.Contains(sara, control) {
			t.Errorf("a teammate's page shows %s", control)
		}
		if !strings.Contains(ravi, control) {
			t.Errorf("the host's page lacks %s, so this test can't see it", control)
		}
	}
	if !strings.Contains(sara, "ravi hosts this review") || !strings.Contains(ravi, "you host this review") {
		t.Error("Who you are doesn't say who hosts")
	}
}
