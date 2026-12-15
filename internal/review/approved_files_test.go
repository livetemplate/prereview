package review

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/livetemplate/handcar/gitdiff"
)

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// TestApproveAndEnd_RecordsWhatWasApproved: the approving `end` event carries
// the content hash of each reviewed file, so a consumer can tell an edit that
// landed after the approval from the approved text. A plain End session
// approves nothing and carries none.
func TestApproveAndEnd_RecordsWhatWasApproved(t *testing.T) {
	c, buf, _ := newStreamController(t)
	c.RepoPath = t.TempDir()
	if err := os.WriteFile(filepath.Join(c.RepoPath, "plan.md"), []byte("# Plan\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ApproveAndEnd(HandcarState{SingleFile: "plan.md", NextStep: "Start building"}, regionCtx("approveAndEnd", nil)); err != nil {
		t.Fatal(err)
	}
	evs := decodeEvents(t, buf.Bytes())
	end := evs[len(evs)-1]
	if end.Event != "end" || len(end.ApprovedFiles) != 1 || end.ApprovedFiles["plan.md"] != sha("# Plan\n") {
		t.Errorf("end = %+v", end)
	}

	c2, buf2, _ := newStreamController(t)
	c2.RepoPath = c.RepoPath
	if _, err := c2.EndSession(HandcarState{SingleFile: "plan.md"}, regionCtx("endSession", nil)); err != nil {
		t.Fatal(err)
	}
	evs = decodeEvents(t, buf2.Bytes())
	if end := evs[len(evs)-1]; end.ApprovedFiles != nil {
		t.Errorf("a plain end names approved files: %v", end.ApprovedFiles)
	}
}

// A review of a folder records its changed files, a deleted one as deleted,
// and a scope too large to list records nothing.
func TestApprovedFiles_Scope(t *testing.T) {
	c := &HandcarController{RepoPath: t.TempDir()}
	if err := os.MkdirAll(filepath.Join(c.RepoPath, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.RepoPath, "docs", "a.md"), []byte("a"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := c.approvedFiles(HandcarState{Files: []gitdiff.FileEntry{
		{Path: "docs/a.md", Status: "M"}, {Path: "gone.md", Status: "D"},
	}})
	if len(got) != 2 || got["docs/a.md"] != sha("a") || got["gone.md"] != ApprovedDeleted {
		t.Errorf("approved = %v", got)
	}

	var many []gitdiff.FileEntry
	for i := range MaxApprovedFiles + 1 {
		many = append(many, gitdiff.FileEntry{Path: fmt.Sprintf("f%d", i), Status: "M"})
	}
	if got := c.approvedFiles(HandcarState{Files: many}); got != nil {
		t.Errorf("a scope over the limit listed %d files", len(got))
	}
}

// The server vouches only for what the tab showed. With an edit the reviewer
// has not refreshed to see, the approval ends the review but names no file.
// With the agent mid-batch it does not end at all (TestApproveAndEnd_RefusedWhileAgentWorks).
func TestApproveAndEnd_StaleViewNamesNoFile(t *testing.T) {
	for name, stale := range map[string]func(*HandcarController, *HandcarState){
		"refresh pending": func(_ *HandcarController, s *HandcarState) { s.PendingRefresh = true },
		"edit not seen":   func(c *HandcarController, _ *HandcarState) { c.reviewedGen.Add(1) },
	} {
		c, buf, _ := newStreamController(t)
		c.RepoPath = t.TempDir()
		if err := os.WriteFile(filepath.Join(c.RepoPath, "plan.md"), []byte("# Plan\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		state := HandcarState{SingleFile: "plan.md", NextStep: "Start building"}
		stale(c, &state)
		if _, err := c.ApproveAndEnd(state, regionCtx("approveAndEnd", nil)); err != nil {
			t.Fatal(err)
		}
		evs := decodeEvents(t, buf.Bytes())
		if end := evs[len(evs)-1]; !end.Approved || end.ApprovedFiles != nil {
			t.Errorf("%s: end = %+v", name, end)
		}
	}
}

// TestApproveAndEnd_RefusedWhileAgentWorks: the next step can't be taken while
// the agent works, by the button or its shortcut: the review stays open.
func TestApproveAndEnd_RefusedWhileAgentWorks(t *testing.T) {
	c, buf, _ := newStreamController(t)
	state := HandcarState{NextStep: "Start building", LLMState: LLMStateWorking}
	got, err := c.ApproveAndEnd(state, regionCtx("approveAndEnd", nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range decodeEvents(t, buf.Bytes()) {
		if ev.Event == "end" {
			t.Fatalf("the review ended while the agent worked: %+v", ev)
		}
	}
	if got.Flash != "The agent is working." {
		t.Errorf("flash = %q", got.Flash)
	}
}
