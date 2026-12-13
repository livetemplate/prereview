package execrun

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/livetemplate/prereview/internal/execrun/execruntest"
)

// workspaceOf makes a folder holding the named repositories.
func workspaceOf(t *testing.T, names ...string) string {
	t.Helper()
	ws, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range names {
		if err := os.Rename(execruntest.GitRepo(t), filepath.Join(ws, n)); err != nil {
			t.Fatal(err)
		}
	}
	return ws
}

// The workspace is the folder holding the repository, found also from a linked
// worktree of it; from the folder itself it is that folder.
func TestWorkspace_Found(t *testing.T) {
	ctx := context.Background()
	ws := workspaceOf(t, "client", "app")
	tree := filepath.Join(ws, "app", ".worktrees", "feature")
	execruntest.Git(t, filepath.Join(ws, "app"), "worktree", "add", "-q", "-b", "feature", tree)
	for from, repo := range map[string]string{filepath.Join(ws, "app"): filepath.Join(ws, "app"), tree: tree, ws: ""} {
		got, r, err := FindWorkspace(ctx, from)
		if err != nil || got != ws || r != repo {
			t.Errorf("from %s: workspace %q repo %q err %v", from, got, r, err)
		}
	}
	execruntest.Git(t, filepath.Join(ws, "app"), "worktree", "add", "-q", "-b", "beside", filepath.Join(ws, "app-r-1"))
	if got := Repositories(ws); !slices.Equal(got, []string{"app", "client"}) {
		t.Errorf("repositories = %v: a linked worktree is not one", got)
	}
}

func TestPlanRepositories(t *testing.T) {
	plan := "# Plan\n\n## Repositories\n1. client\n2. `app/` (tested against)\n- client\n\n## Steps\n1. other\n"
	if got := planRepositories(plan); !slices.Equal(got, []string{"client", "app"}) {
		t.Errorf("got %v", got)
	}
}

const twoRepoPlan = "# Plan\n\nBoth change.\n\n## Repositories\n1. client\n2. app\n"

// toMultiApproval drives a workspace run to the page with its goal and plan.
func toMultiApproval(t *testing.T, plan, goal string) (*session, string) {
	t.Helper()
	ws := workspaceOf(t, "client", "app", "unrelated")
	s := &session{t: t, store: newStore(t), reviews: &fakeReviews{}, forge: &fakeForge{}, notes: &fakeNotifier{}}
	r, err := s.store.Create("", "fix both", Options{Workspace: ws, NoWatch: true})
	if err != nil {
		t.Fatal(err)
	}
	s.id = r.ID
	out, r, _ := s.call(false)
	if r.Stage != StagePlanDraft || r.Worktree != "" || !strings.Contains(out, "app, client, unrelated") {
		t.Fatalf("start: stage %q worktree %q\n%s", r.Stage, r.Worktree, out)
	}
	s.write(planFile, plan)
	if _, r, _ = s.call(true); r.Stage != StageGoalDraft {
		t.Fatalf("stage %q", r.Stage)
	}
	s.write(goalFile, goal)
	if _, r, _ = s.call(true); r.Stage != StageGoalReview {
		t.Fatalf("stage %q", r.Stage)
	}
	return s, ws
}

// Only the listed repositories get worktrees, side by side in the run's
// folder, so one reaches the other's copy by a relative path. Checks run from
// that folder, and a protected file is named from it. A later plan edit adds
// no repository.
func TestMultiRepo_WorktreesAndChecksFromTheRunFolder(t *testing.T) {
	goal := "## Done when\n- `test -f client/done.txt && test -f app/done.txt` exits 0.\n\n## Must stay true\n- `client/a.txt` stays as it is.\n"
	s, ws := toMultiApproval(t, twoRepoPlan, goal)
	s.approvePage(approvalFile)
	out, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageBuild {
		t.Fatalf("stage %q err %v\n%s", r.Stage, err, out)
	}
	root := filepath.Join(ws, "exec-"+r.ID)
	repos := r.Repos()
	if r.Root != root || r.Dir() != root || len(repos) != 2 || repos[0].Name != "client" || repos[1].Worktree != filepath.Join(root, "app") {
		t.Fatalf("run: root %q repos %+v", r.Root, repos)
	}
	for _, other := range []string{filepath.Join(root, "unrelated"), filepath.Join(ws, "unrelated-"+r.ID)} {
		if _, err := os.Stat(other); err == nil {
			t.Errorf("%s was made", other)
		}
	}
	if _, err := os.Stat(filepath.Join(repos[1].Worktree, "..", "client", "a.txt")); err != nil {
		t.Errorf("app cannot reach client's copy: %v", err)
	}
	if r.Locked["client/a.txt"] == "" {
		t.Errorf("locked = %v", r.Locked)
	}
	s.write(planFile, strings.Replace(twoRepoPlan, "2. app", "2. app\n3. unrelated", 1))
	for _, st := range repos {
		work(t, &Run{RepoState: *st}, "done.txt", "ok\n")
	}
	out, r, _ = s.call(true)
	if r.Stage != StageCodeReview || len(r.Repos()) != 2 || !strings.Contains(out, "ok") {
		t.Fatalf("stage %q repos %d\n%s", r.Stage, len(r.Repos()), out)
	}
}

// A name that is not a repository of the workspace sends the plan back.
func TestMultiRepo_UnknownNameIsRefused(t *testing.T) {
	ws := workspaceOf(t, "client", "app")
	for _, plan := range []string{"# Plan\n", "## Repositories\n1. ../../etc\n", "## Repositories\n1. nope\n"} {
		if listProblem(ws, plan) == "" {
			t.Errorf("accepted %q", plan)
		}
	}
}

// Under a go.work that lists only the reviewer's checkouts, a run folder gets
// its own, and a worktree of one gets GOWORK=off.
func TestGoWork_RunCopiesAreWhatGoBuilds(t *testing.T) {
	ws := t.TempDir()
	write := func(p, text string) {
		t.Helper()
		full := filepath.Join(ws, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("go.work", "go 1.26\n\nuse (\n\t./app\n)\n")
	write("app/go.mod", "module ex/app\n\ngo 1.26\n")
	write("app-r-1/go.mod", "module ex/app\n\ngo 1.26\n")
	write("exec-r-1/app/go.mod", "module ex/app\n\ngo 1.26\n")
	if got := goEnv(filepath.Join(ws, "app-r-1")); len(got) != 1 || got[0] != "GOWORK=off" {
		t.Errorf("a worktree beside: %v", got)
	}
	if got := goEnv(filepath.Join(ws, "app")); got != nil {
		t.Errorf("a listed module: %v", got)
	}
	if err := writeGoWork(filepath.Join(ws, "exec-r-1"), []string{"app"}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(ws, "exec-r-1", "go.work")); !strings.Contains(string(data), "./app") || !strings.Contains(string(data), "go 1.26") {
		t.Errorf("go.work = %q", data)
	}
}

// toTwoCodeReviews takes a two-repository run to its first code review, each
// repository with a change and a remote of its own.
func toTwoCodeReviews(t *testing.T) (*session, *Run, []string) {
	t.Helper()
	goal := "## Done when\n- `test -f client/done.txt && test -f app/done.txt` exits 0.\n\n## Must stay true\n- The login works.\n"
	s, _ := toMultiApproval(t, twoRepoPlan, goal)
	s.approvePage(approvalFile)
	_, r, _ := s.call(true)
	var remotes []string
	for _, st := range r.Repos() {
		bare := filepath.Join(t.TempDir(), "origin.git")
		execruntest.Git(t, t.TempDir(), "init", "-q", "--bare", bare)
		execruntest.Git(t, st.Repo, "remote", "add", "origin", bare)
		execruntest.Git(t, st.Repo, "config", "user.name", "t")
		execruntest.Git(t, st.Repo, "config", "user.email", "t@example.com")
		work(t, &Run{RepoState: *st}, "done.txt", "ok\n")
		remotes = append(remotes, bare)
	}
	_, r, _ = s.call(true)
	if r.Stage != StageCodeReview {
		t.Fatalf("stage %q", r.Stage)
	}
	return s, r, remotes
}

func (s *session) nothingPushed(r *Run, remotes []string, when string) {
	s.t.Helper()
	for _, bare := range remotes {
		if out := execruntest.Git(s.t, bare, "branch", "--list", r.Branch); out != "" {
			s.t.Fatalf("%s: pushed to %s", when, bare)
		}
	}
	if len(s.forge.prs) != 0 {
		s.t.Fatalf("%s: a pull request was opened", when)
	}
}

// One code review shows both repositories, with a commit answer for each;
// nothing is pushed until the one last review is approved, which then pushes
// both, opens both pull requests and links them.
func TestMultiRepo_NothingPushedUntilAllApproved(t *testing.T) {
	s, r, remotes := toTwoCodeReviews(t)
	if got := s.reviews.targets[len(s.reviews.targets)-1]; got != filepath.Join(s.store.Dir(s.id), reviewDir) {
		t.Fatalf("the review shows %s", got)
	}
	s.nothingPushed(r, remotes, "at the code review")
	s.approve()
	out, r, _ := s.call(true)
	if r.Stage != StageCommit || !strings.Contains(out, "client") || !strings.Contains(out, "pr-app.md") {
		t.Fatalf("commit: stage %q\n%s", r.Stage, out)
	}
	for _, st := range r.Repos() {
		commit(t, &Run{RepoState: *st}, "Add done to "+st.Name)
		s.write("pr-"+st.Name+".md", "Change "+st.Name+"\n\nWhy.\n")
	}
	_, r, _ = s.call(true)
	if r.Stage != StagePushReview {
		t.Fatalf("stage %q", r.Stage)
	}
	page := s.read(pushFile)
	for _, want := range []string{repoHeading("client"), repoHeading("app"), "Change client", "Change app", "+ok"} {
		if !strings.Contains(page, want) {
			t.Errorf("no %q on the last review:\n%s", want, page)
		}
	}
	s.nothingPushed(r, remotes, "while the last review is open")
	s.approve()
	out, r, err := s.call(true)
	if err != nil || r.Stage != StageDone || len(s.forge.prs) != 2 || len(s.forge.edits) != 2 {
		t.Fatalf("stage %q err %v prs %d\n%s", r.Stage, err, len(s.forge.prs), out)
	}
	for i, bare := range remotes {
		if execruntest.Git(t, bare, "rev-parse", r.Branch) != r.Repos()[i].Pushed || r.Repos()[i].Pushed == "" {
			t.Errorf("repository %d is not pushed", i)
		}
	}
	if !strings.Contains(s.forge.edits[0], "merged in this order") {
		t.Errorf("not linked: %q", s.forge.edits[0])
	}
}

// The second push fails after the first succeeded: a resume pushes only what
// is missing and does not ask again.
func TestMultiRepo_PartialPushResumes(t *testing.T) {
	s, r, remotes := toTwoCodeReviews(t)
	s.approve()
	_, r, _ = s.call(true)
	for _, st := range r.Repos() {
		commit(t, &Run{RepoState: *st}, "x")
		s.write("pr-"+st.Name+".md", "T\n")
	}
	_, r, _ = s.call(true)
	if err := os.Rename(remotes[1], remotes[1]+".away"); err != nil {
		t.Fatal(err)
	}
	s.approve()
	var stop *StopError
	_, r, err := s.call(true)
	if !errors.As(err, &stop) || r.Stage != StagePushReview || r.Repos()[0].Pushed == "" || r.Repos()[1].Pushed != "" || r.Name != "client" {
		t.Fatalf("partial: stage %q err %v repos %+v", r.Stage, err, r.Repos())
	}
	if err := os.Rename(remotes[1]+".away", remotes[1]); err != nil {
		t.Fatal(err)
	}
	opens := s.reviews.opens
	if _, r, err = s.call(false); err != nil || r.Stage != StageDone || s.reviews.opens != opens || len(s.forge.prs) != 2 {
		t.Fatalf("resume: stage %q err %v prs %d", r.Stage, err, len(s.forge.prs))
	}
}

// A link where the run's folder or its go.work goes is not written through.
func TestMultiRepo_LinksAreNotWrittenThrough(t *testing.T) {
	ws, away := t.TempDir(), t.TempDir()
	if err := os.Symlink(away, filepath.Join(ws, "exec-r-1")); err != nil {
		t.Fatal(err)
	}
	if err := ownFolder(filepath.Join(ws, "exec-r-1")); err == nil {
		t.Error("a link was taken as the run's folder")
	}
	root := filepath.Join(ws, "run")
	if err := ownFolder(root); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "app", "go.mod"), []byte("module a\n\ngo 1.26\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(away, "mine")
	if err := os.WriteFile(target, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(root, "go.work")); err != nil {
		t.Fatal(err)
	}
	if err := writeGoWork(root, []string{"app"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(target); string(got) != "keep" {
		t.Errorf("written through the link: %q", got)
	}
}

// What is saved keeps the repositories in their order, even from inside a call
// working on another one.
func TestMultiRepo_SaveKeepsTheOrder(t *testing.T) {
	s, r, _ := toTwoCodeReviews(t)
	if err := r.on(1, func() error {
		if r.Name != "app" {
			t.Fatalf("on(1) = %s", r.Name)
		}
		return r.on(1, func() error { return s.store.Save(r) })
	}); err != nil {
		t.Fatal(err)
	}
	if r.on(1, func() error { return s.store.Save(r) }) != nil {
		t.Fatal("save")
	}
	saved, err := s.store.Load(s.id)
	if err != nil || saved.Name != "client" || saved.More[0].Name != "app" || r.Name != "client" {
		t.Fatalf("saved %s, %s; in memory %s", saved.Name, saved.More[0].Name, r.Name)
	}
}

// Both pull requests open and quiet: the merges come one at a time, in order,
// and everything is cleaned up after the last. A bot's comment is answered in
// its own repository.
func TestMultiRepo_MergeOrderAndBotFix(t *testing.T) {
	s, r, remotes := toTwoCodeReviews(t)
	r.NoWatch = false
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	s.approve()
	_, r, _ = s.call(true)
	for _, st := range r.Repos() {
		commit(t, &Run{RepoState: *st}, "x")
		s.write("pr-"+st.Name+".md", "T "+st.Name+"\n")
	}
	s.call(true)
	s.approve()
	_, r, err := s.call(true)
	if !errors.Is(err, ErrHandedOff) || r.Stage != StageWatch {
		t.Fatalf("stage %q err %v", r.Stage, err)
	}
	heads := map[string]string{r.Repos()[0].Worktree: r.Repos()[0].Pushed, r.Repos()[1].Worktree: r.Repos()[1].Pushed}
	infos := map[string]PRInfo{}
	for dir, head := range heads {
		infos[dir] = PRInfo{State: "OPEN", Head: head}
	}
	app := r.Repos()[1].Worktree
	in := infos[app]
	in.Items = []PRItem{{Key: "c1", Author: "b[bot]", Bot: true, Body: "x"}}
	infos[app] = in
	s.forge.byDir = infos
	_, r, _ = s.call(true)
	if r.Stage != StageFix || r.Commented != 1 || !r.BotRound {
		t.Fatalf("stage %q commented %d", r.Stage, r.Commented)
	}
	work(t, &Run{RepoState: *r.Repos()[1]}, "done.txt", "ok again\n")
	commit(t, &Run{RepoState: *r.Repos()[1]}, "fix")
	out, r, _ := s.call(true)
	if r.Stage != StageWatch || execruntest.Git(t, remotes[1], "rev-parse", r.Branch) != r.Repos()[1].Pushed || r.Name != "client" {
		t.Fatalf("bot fix: stage %q\n%s", r.Stage, out)
	}
	in = infos[app]
	in.Head = r.Repos()[1].Pushed
	infos[app] = in
	for n, name := range []string{"client", "app"} {
		_, r, _ = s.call(true)
		if r.Stage != StageMerge {
			t.Fatalf("merge %d: stage %q", n, r.Stage)
		}
		if page := s.read("merge-" + name + ".md"); !strings.Contains(page, "T "+name) {
			t.Fatalf("merge %d is not %s:\n%s", n, name, page)
		}
		s.approvePage("merge-" + name + ".md")
		_, r, _ = s.call(true)
		if n == 0 && (r.Stage != StageWatch || !r.Repos()[0].Merged || r.Repos()[1].Merged) {
			t.Fatalf("after the first merge: stage %q", r.Stage)
		}
	}
	if r.Stage != StageDone || len(s.forge.merged) != 2 {
		t.Fatalf("stage %q merged %v", r.Stage, s.forge.merged)
	}
	if _, err := os.Stat(r.Root); !os.IsNotExist(err) {
		t.Errorf("the run folder stays: %v\n%s", err, s.out.String())
	}
}

// A reply drafted for one repository's pull request is posted only after it
// was on the approved page, and as the page had it.
func TestMultiRepo_ReplyIsOnThePage(t *testing.T) {
	s, r, _ := toTwoCodeReviews(t)
	r.NoWatch = false
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	s.approve()
	_, r, _ = s.call(true)
	for _, st := range r.Repos() {
		commit(t, &Run{RepoState: *st}, "x")
		s.write("pr-"+st.Name+".md", "T "+st.Name+"\n")
	}
	s.call(true)
	s.approve()
	_, r, _ = s.call(true)
	infos := map[string]PRInfo{}
	for _, st := range r.Repos() {
		infos[st.Worktree] = PRInfo{State: "OPEN", Head: st.Pushed}
	}
	app := r.Repos()[1].Worktree
	in := infos[app]
	in.Items = []PRItem{{Key: "c1", Author: "sam", Body: "Why?"}}
	infos[app] = in
	s.forge.byDir = infos
	_, r, _ = s.call(true)
	s.write(repliesFile, "Because.\n")
	_, r, _ = s.call(true)
	if r.Stage != StagePushReview {
		t.Fatalf("stage %q", r.Stage)
	}
	page := s.read(pushFile)
	if !strings.Contains(page, replyHeading) || !strings.Contains(page, "Because.") || len(s.forge.comments) != 0 {
		t.Fatalf("the reply is not on the page:\n%s", page)
	}
	s.approve()
	s.write(repliesFile, "Something else entirely.\n")
	if _, r, _ = s.call(true); r.Stage != StageWatch || len(s.forge.comments) != 1 || s.forge.comments[0] != "Because." {
		t.Fatalf("stage %q posted %q", r.Stage, s.forge.comments)
	}
}

// A line that links one repository to another by a folder here is not let
// through to the review.
func TestMultiRepo_LeftoverLinkStops(t *testing.T) {
	goal := "## Done when\n- `true` exits 0.\n\n## Must stay true\n- It works.\n"
	s, ws := toMultiApproval(t, twoRepoPlan, goal)
	s.approvePage(approvalFile)
	_, r, _ := s.call(true)
	work(t, &Run{RepoState: *r.Repos()[1]}, "go.mod", "module app\n\nreplace lib => ../client\n")
	out, r, _ := s.call(true)
	if r.Stage != StageBuild || !strings.Contains(out, "app/go.mod: replace lib => ../client") {
		t.Fatalf("stage %q\n%s", r.Stage, out)
	}
	for line, want := range map[string]bool{
		`"x": "file:../client"`:        true,
		`"x": "^1.2.0"`:                false,
		"const dir = \"" + ws + "/x\"": true,
		"see ../client for details":    false,
	} {
		if got := isLocalLink("package.json", line, ws); got != want {
			t.Errorf("%s = %v", line, got)
		}
	}
}

// A run whose work changed nothing stops for the reviewer rather than going
// round between the checks and the code review.
func TestMultiRepo_NothingChangedPauses(t *testing.T) {
	goal := "## Done when\n- `true` exits 0.\n\n## Must stay true\n- It works.\n"
	s, _ := toMultiApproval(t, twoRepoPlan, goal)
	s.approvePage(approvalFile)
	s.call(true)
	if _, r, _ := s.call(true); r.Stage != StagePaused || !strings.Contains(r.PausedReason, "no repository has changed") {
		t.Fatalf("stage %q %s", r.Stage, r.PausedReason)
	}
}

// A change to a repository whose pull request is merged is not sent: cleanup
// would delete the commits.
func TestMultiRepo_ChangeToAMergedRepoPauses(t *testing.T) {
	s, r, _ := toTwoCodeReviews(t)
	r.Stage, r.Merged, r.Handed = StageCheck, true, false
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	if _, r, _ := s.call(false); r.Stage != StagePaused || !strings.Contains(r.PausedReason, "already merged") {
		t.Fatalf("stage %q %s", r.Stage, r.PausedReason)
	}
}

// A later repository's failing checks do not hold up the merge of the first,
// which is what they are waiting for.
func TestMultiRepo_LaterChecksDoNotBlockTheFirstMerge(t *testing.T) {
	s, r, _ := toTwoCodeReviews(t)
	r.Stage, r.Handed = StageWatch, false
	for i, st := range r.Repos() {
		st.PR = "https://github.com/a/b/pull/" + st.Name
		st.Pushed = execruntest.Git(t, st.Worktree, "rev-parse", "HEAD")
		_ = i
	}
	s.forge.byDir = map[string]PRInfo{
		r.Repos()[0].Worktree: {State: "OPEN", Head: r.Repos()[0].Pushed},
		r.Repos()[1].Worktree: {State: "OPEN", Head: r.Repos()[1].Pushed, Failing: []string{"build"}, Pending: true},
	}
	s.write("pr-client.md", "T\n")
	if err := s.store.Save(r); err != nil {
		t.Fatal(err)
	}
	s.call(false)
	if _, r, _ := s.call(true); r.Stage != StageMerge {
		t.Fatalf("stage %q", r.Stage)
	}
}

// A check that fails on the second pull request after the first merged asks
// about that: what fails, after what, and options to update the dependency
// or wait for a release, each doing what it says.
func TestMultiRepo_CheckFailsAfterAMerge(t *testing.T) {
	for pick, want := range map[string]Stage{updateDependency: StageBuild, waitForRelease: StageWatch} {
		s, r, _ := toTwoCodeReviews(t)
		r.Stage, r.Handed = StageWatch, false
		for _, st := range r.Repos() {
			st.PR = "https://github.com/a/b/pull/7"
			st.Pushed = execruntest.Git(t, st.Worktree, "rev-parse", "HEAD")
		}
		first, second := r.Repos()[0], r.Repos()[1]
		first.Merged = true
		s.forge.byDir = map[string]PRInfo{
			first.Worktree:  {State: "MERGED", Head: first.Pushed},
			second.Worktree: {State: "OPEN", Head: second.Pushed, Failing: []string{"e2e"}},
		}
		if err := s.store.Save(r); err != nil {
			t.Fatal(err)
		}
		s.call(false) // hands the watch to the agent
		if _, r, _ = s.call(true); r.Stage != StagePaused || r.PausedRelease == nil {
			t.Fatalf("no pause on the failing check: stage %q", r.Stage)
		}
		s.call(false) // opens the question in a review: this run has work to show
		q := s.reviews.asked[len(s.reviews.asked)-1]
		step := q.Steps[len(q.Steps)-1]
		if !strings.Contains(step.Prompt, "e2e fails after "+first.Name+" merged") || step.Options[0].Label != updateDependency || step.Options[1].Label != waitForRelease {
			t.Errorf("the question reads %q with %+v", step.Prompt, step.Options)
		}
		s.reviews.picked = []string{pick}
		out, got, _ := s.call(true)
		var next Stage
		for _, e := range s.store.Timeline(s.id) {
			if e.Stage != "" {
				next = e.Stage
			}
		}
		if next != want && got.Stage != want {
			t.Errorf("%s: the run went to %q (now %s), want %s\n%s", pick, next, got.Stage, want, out)
		}
		if pick == updateDependency && !strings.Contains(out, "Make "+second.Name+" require the newest released version of "+first.Name) {
			t.Errorf("the agent is not told to update the dependency:\n%s", out)
		}
	}
}
