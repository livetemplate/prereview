package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/livetemplate/handcar/internal/names"
	"github.com/livetemplate/handcar/internal/skills"
)

// libFor is a test library folder beside home: the ownership record has to
// survive between an install and the sync that follows it.
func libFor(home string) string { return filepath.Join(filepath.Dir(home), filepath.Base(home)+"-lib") }

// writeAsPrereview puts body at rel as an older binary would have:
// recorded in the ownership record, so the next sync treats a difference as an
// upgrade, not a hand edit.
func writeAsPrereview(t *testing.T, home, rel, body string) {
	t.Helper()
	err := skills.Own(libFor(home), func(o *skills.Owner) error {
		return o.Put(filepath.Join(home, filepath.FromSlash(rel)), []byte(body), 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func syncByClient(rs []skills.ClientSync) map[string]skills.ClientSync {
	m := map[string]skills.ClientSync{}
	for _, r := range rs {
		m[r.Client] = r
	}
	return m
}

// TestSyncInstalledSkills is the #208 contract: every installed integration is
// kept current on launch; nothing is installed uninvited; a hand edit is left
// and reported.
func TestSyncInstalledSkills(t *testing.T) {
	read := func(t *testing.T, home, rel string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(home, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	t.Run("nothing installed → nothing written", func(t *testing.T) {
		home := t.TempDir()
		if rs := syncInstalledSkills(home, libFor(home)); rs != nil {
			t.Errorf("results = %+v, want none", rs)
		}
		if entries, _ := os.ReadDir(home); len(entries) != 0 {
			t.Errorf("home gained %v", entries)
		}
	})

	t.Run("installed and current → no result", func(t *testing.T) {
		home := t.TempDir()
		for _, id := range clientIDs() {
			if _, err := installClient(home, libFor(home), id); err != nil {
				t.Fatal(err)
			}
		}
		if rs := syncInstalledSkills(home, libFor(home)); rs != nil {
			t.Errorf("results = %+v, want none", rs)
		}
	})

	// Folders other commands or rules share: an existing folder is not an install.
	for _, tc := range []struct{ id, dir, other string }{
		{"gemini", ".gemini/commands", "deploy.toml"},
		{"cursor", ".cursor/rules", "style.mdc"},
		{"opencode", ".config/opencode/commands", "ship.md"},
		{"aider", ".config/prereview", "ui-prefs.json"},
	} {
		t.Run(tc.id+": a shared folder without handcar's file → untouched", func(t *testing.T) {
			home := t.TempDir()
			mustWriteFile(t, filepath.Join(home, filepath.FromSlash(tc.dir), tc.other), []byte("theirs"))
			if rs := syncInstalledSkills(home, libFor(home)); rs != nil {
				t.Errorf("results = %+v, want none", rs)
			}
			target, _ := clientByID(tc.id)
			for _, f := range target.files {
				if _, err := os.Stat(clientPath(home, f)); !os.IsNotExist(err) {
					t.Errorf("%s was created (err=%v)", f.rel, err)
				}
			}
		})
	}

	t.Run("a stale file from an older binary → refreshed, others left", func(t *testing.T) {
		home := t.TempDir()
		if _, err := installClient(home, libFor(home), "codex"); err != nil {
			t.Fatal(err)
		}
		writeAsPrereview(t, home, ".codex/skills/handcar/SKILL.md", "old")
		got := syncByClient(syncInstalledSkills(home, libFor(home)))
		r, ok := got["codex"]
		if !ok || r.State != skills.Refreshed || len(r.Paths) != 1 || !strings.HasSuffix(r.Paths[0], filepath.FromSlash(".codex/skills/handcar/SKILL.md")) {
			t.Fatalf("codex = %+v, want refreshed with the one stale path", r)
		}
		if read(t, home, ".codex/skills/handcar/SKILL.md") == "old" {
			t.Error("stale SKILL.md not rewritten")
		}
		if len(got) != 1 {
			t.Errorf("results = %+v, want only codex", got)
		}
	})

	t.Run("claude: missing reference.md → recreated; ready flag set", func(t *testing.T) {
		home := t.TempDir()
		if _, err := installClient(home, libFor(home), "claude"); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(home, ".claude/skills/handcar/reference.md")); err != nil {
			t.Fatal(err)
		}
		rs := syncInstalledSkills(home, libFor(home))
		if !skills.AnyRefreshed(rs, "claude") {
			t.Fatalf("claude not refreshed: %+v", rs)
		}
		if read(t, home, ".claude/skills/handcar/reference.md") != skillReferenceMD {
			t.Error("reference.md not restored")
		}
	})

	t.Run("codex: a copy whose folder is gone isn't recreated", func(t *testing.T) {
		home := t.TempDir()
		if _, err := installClient(home, libFor(home), "codex"); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(filepath.Join(home, ".agents")); err != nil {
			t.Fatal(err)
		}
		if rs := syncInstalledSkills(home, libFor(home)); rs != nil {
			t.Errorf("results = %+v, want none", rs)
		}
		if _, err := os.Stat(filepath.Join(home, ".agents")); !os.IsNotExist(err) {
			t.Errorf(".agents was recreated (err=%v)", err)
		}
	})

	t.Run("a hand-edited file → left byte-identical and reported, with the fix", func(t *testing.T) {
		home := t.TempDir()
		if _, err := installClient(home, libFor(home), "cursor"); err != nil {
			t.Fatal(err)
		}
		rule := filepath.Join(home, ".cursor/rules/handcar.mdc")
		mustWriteFile(t, rule, []byte("my own rule"))
		r := syncByClient(syncInstalledSkills(home, libFor(home)))["cursor"]
		if r.State != skills.EditedThere || r.Fix() != "handcar --install-skill --client=cursor" {
			t.Errorf("cursor = %+v (fix %q), want edited with the install fix", r, r.Fix())
		}
		if read(t, home, ".cursor/rules/handcar.mdc") != "my own rule" {
			t.Error("the edit was overwritten")
		}
		if skills.AnyRefreshed([]skills.ClientSync{r}, "claude") {
			t.Error("an edited cursor rule must not set the Claude ready flag")
		}

		// --install-skill takes this binary's copy back and records it, so the
		// next launch is quiet.
		if _, err := installClient(home, libFor(home), "cursor"); err != nil {
			t.Fatal(err)
		}
		if read(t, home, ".cursor/rules/handcar.mdc") == "my own rule" {
			t.Error("install didn't overwrite the edit")
		}
		if rs := syncInstalledSkills(home, libFor(home)); rs != nil {
			t.Errorf("after install, results = %+v, want none", rs)
		}
	})

	t.Run("an install with no ownership record → adopted once", func(t *testing.T) {
		home := t.TempDir()
		// What every install made before #208 looks like: files, no record.
		mustWriteFile(t, filepath.Join(home, ".claude/skills/handcar/SKILL.md"), []byte("# skill from v0.28"))
		r := syncByClient(syncInstalledSkills(home, libFor(home)))["claude"]
		if r.State != skills.Refreshed {
			t.Fatalf("claude = %+v, want refreshed", r)
		}
		if read(t, home, ".claude/skills/handcar/SKILL.md") != skillMD {
			t.Error("unrecorded SKILL.md not adopted")
		}
		if rs := syncInstalledSkills(home, libFor(home)); rs != nil {
			t.Errorf("second launch results = %+v, want none", rs)
		}
	})

	t.Run("aider's script keeps its executable bit", func(t *testing.T) {
		home := t.TempDir()
		if _, err := installClient(home, libFor(home), "aider"); err != nil {
			t.Fatal(err)
		}
		writeAsPrereview(t, home, ".config/handcar/aider/handcar-aider.sh", "#!/bin/sh\nold\n")
		script := filepath.Join(home, ".config/handcar/aider/handcar-aider.sh")
		if err := os.Chmod(script, 0o755); err != nil {
			t.Fatal(err)
		}
		if r := syncByClient(syncInstalledSkills(home, libFor(home)))["aider"]; r.State != skills.Refreshed {
			t.Fatalf("aider = %+v, want refreshed", r)
		}
		fi, err := os.Stat(script)
		if err != nil || fi.Mode().Perm() != 0o755 {
			t.Errorf("script mode = %v (err %v), want 0755", fi.Mode().Perm(), err)
		}
	})

	t.Run("no library folder → each installed target reported failed", func(t *testing.T) {
		home := t.TempDir()
		mustWriteFile(t, filepath.Join(home, ".gemini/commands/handcar.toml"), []byte("x"))
		r := syncByClient(syncInstalledSkills(home, ""))["gemini"]
		if r.State != skills.Failed || !strings.Contains(r.Status(), "HANDCAR_LIBRARY_DIR") {
			t.Errorf("gemini = %+v, want failed naming HANDCAR_LIBRARY_DIR", r)
		}
	})
}

func TestReportSkillSyncs(t *testing.T) {
	var b bytes.Buffer
	reportSkillSyncs(&b, []skills.ClientSync{
		{Client: "claude", Name: "Claude Code", Paths: []string{"/h/.claude/skills/handcar/SKILL.md"}, State: skills.Refreshed},
		{Client: "cursor", Name: "cursor-agent", Paths: []string{"/h/.cursor/rules/handcar.mdc"}, State: skills.EditedThere},
	})
	out := b.String()
	for _, want := range []string{
		"refreshed the Claude Code integration", "/h/.claude/skills/handcar/SKILL.md", "reload it in Claude Code",
		"cursor-agent integration was not updated", "edited there — not updated", "handcar --install-skill --client=cursor",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stderr missing %q:\n%s", want, out)
		}
	}
	b.Reset()
	reportSkillSyncs(&b, nil)
	if b.Len() != 0 {
		t.Errorf("nothing to report printed %q", b.String())
	}
}

// TestSkill_HoldAndLock: the skill tells the agent how the two writers take
// turns (#304): what it gets when the reviewer stops, why to keep a batch
// short, and what a clash means.
func TestSkill_HoldAndLock(t *testing.T) {
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	skill, ref := read("skill/SKILL.md"), read("skill/reference.md")
	for _, want := range []string{
		`cause:"reviewer_edit"`, "`ranges`", "Read those\n     ranges before you act on any comment",
		"the reviewer cannot type", "run `watch` again", `cause:"clash"`, "do not write your\n     lines again",
	} {
		if !strings.Contains(skill, want) {
			t.Errorf("SKILL.md lacks %q", want)
		}
	}
	for _, want := range []string{"`reviewer_edit`", "`hold_ended:true`", "`clash`", `"ranges":{"docs/readme.md":[[12,14],[40,40]]}`, "Keep batches\n  short"} {
		if !strings.Contains(ref, want) {
			t.Errorf("reference.md lacks %q", want)
		}
	}
}

// #304 M2: the skill tells the agent that handcar applies an exact suggestion
// itself, so the agent does not apply it a second time.
func TestSkill_AcceptAppliedByPrereview(t *testing.T) {
	for path, wants := range map[string][]string{
		"skill/SKILL.md":     {`cause:"accept"`, `cause:"revert"`, "do not apply it and do not run `handcar applied`", "could not write itself"},
		"skill/reference.md": {"`accept` and `revert`: handcar wrote the file itself", `"by":"handcar"`, "`clash`, `accept` or `revert`"},
	} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range wants {
			if !strings.Contains(string(b), want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
	}
}

// #304 M3: the skill gives the agent the five rules for a pause in the
// reviewer's writing that asks for suggestions, and says what the event at the
// end of the hold then carries.
func TestSkill_ReviewerEditRules(t *testing.T) {
	for path, wants := range map[string][]string{
		"skill/SKILL.md": {
			"`suggest:true`", "no `hold_ended`",
			"1. Read each range and the five lines around it.",
			"2. Send at most three suggestions per event, with `handcar suggest`.",
			"3. Send none when the text is good.",
			"4. Do not edit the file",
			"5. Skip a range that already holds an open suggestion of yours whose",
			"left alone for a few\n     seconds",
			"only the lines that no earlier event named",
		},
		"skill/reference.md": {"`suggest:true`", "at most three", "do not edit the file", "The event records no version.", `"suggest":true}`},
	} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range wants {
			if !strings.Contains(string(b), want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
	}
}

// #304 M4: the skill tells the learner that an edit is a signal, how to cite
// it, and to ask when it cannot tell why the reviewer made it.
func TestSkill_LearnFromEdits(t *testing.T) {
	for path, wants := range map[string][]string{
		"skill/SKILL.md": {
			"`reviewer-edits.jsonl`", "Learn the pattern of a change", "two or more edits\n  with the same pattern",
			"handcar learn ask --job", "\"A one-time fix, no rule\"", "at most two questions\n  per job",
		},
		"skill/reference.md": {"`handcar learn ask --job <id> --edit <record id>", "one per edit record"},
	} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range wants {
			if !strings.Contains(string(b), want) {
				t.Errorf("%s lacks %q", path, want)
			}
		}
	}
}

// The skill describes exec as taking a task to a change sent the team's way,
// never as ending at a pull request: an agent told that refused in a folder
// with no git repository.
func TestSkill_ExecIsNotOnlyPullRequests(t *testing.T) {
	data, err := os.ReadFile("skill/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"through to a pull request", "towards a pull request"} {
		if strings.Contains(string(data), bad) {
			t.Errorf("the skill still says %q", bad)
		}
	}
	if !strings.Contains(string(data), "make-repository") {
		t.Error("the skill does not say what to do in a folder with no git repository")
	}
}

// TestSkillSync_RemovesOldSkill: an integration prereview installed moves to the
// handcar paths on the next launch, for every client, and the old copy is
// removed, so the agent never loads two. An old copy you edited is left and
// reported.
func TestSkillSync_RemovesOldSkill(t *testing.T) {
	for _, tgt := range clientTargets() {
		t.Run(tgt.id, func(t *testing.T) {
			home := t.TempDir()
			for _, f := range tgt.files {
				writeAsPrereview(t, home, names.Old(f.rel), "an older binary's copy\n")
			}
			rs := syncByClient(syncInstalledSkills(home, libFor(home)))
			if r := rs[tgt.id]; r.State != skills.Refreshed {
				t.Fatalf("%s = %+v, want refreshed", tgt.id, r)
			}
			for _, f := range tgt.files {
				if b, err := os.ReadFile(clientPath(home, f)); err != nil || string(b) != f.body {
					t.Errorf("%s not written with this binary's copy (err %v)", f.rel, err)
				}
				if _, err := os.Stat(oldClientPath(home, f)); !os.IsNotExist(err) {
					t.Errorf("old copy %s still there (err %v)", names.Old(f.rel), err)
				}
			}
		})
	}

	t.Run("an edited old copy is left", func(t *testing.T) {
		home := t.TempDir()
		tgt, _ := clientByID("cursor")
		f := tgt.files[0]
		writeAsPrereview(t, home, names.Old(f.rel), "an older binary's copy\n")
		if err := os.WriteFile(oldClientPath(home, f), []byte("my edit\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		r := syncByClient(syncInstalledSkills(home, libFor(home)))["cursor"]
		if r.State != skills.EditedThere || len(r.Paths) != 1 || r.Paths[0] != oldClientPath(home, f) {
			t.Fatalf("cursor = %+v, want the edited old copy reported", r)
		}
		if b, _ := os.ReadFile(oldClientPath(home, f)); string(b) != "my edit\n" {
			t.Fatal("removed or rewrote an old copy you edited")
		}
	})
}
