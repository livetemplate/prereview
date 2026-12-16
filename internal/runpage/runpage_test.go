package runpage

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/livetemplate/handcar/internal/execrun"
	"github.com/livetemplate/handcar/internal/execrun/execruntest"
	rq "github.com/livetemplate/handcar/internal/review"
)

// stop is a stand-in review: it answers with its name and records what posts.
type stop struct {
	srv   *httptest.Server
	posts []string
}

func newStop(t *testing.T, name string) *stop {
	s := &stop{}
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			s.posts = append(s.posts, r.URL.Path+" origin="+r.Header.Get("Origin"))
		}
		w.Header().Set("Referrer-Policy", "no-referrer") // as an older review did
		_, _ = io.WriteString(w, name+" "+r.URL.Path)
	}))
	t.Cleanup(s.srv.Close)
	return s
}

type page struct {
	t     *testing.T
	store execrun.Store
	id    string
	url   string
	c     *http.Client
}

func newPage(t *testing.T) *page {
	store := execrun.Store{Root: t.TempDir()}
	r, err := store.Create(execruntest.GitRepo(t), "fix the login", execrun.Options{})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(Server{Store: store, ID: r.ID, Token: "secret", Files: http.NotFoundHandler(), Prefs: filepath.Join(t.TempDir(), "ui-prefs.json")})
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return &page{t: t, store: store, id: r.ID, url: srv.URL, c: &http.Client{Jar: jar}}
}

// stopsAt puts the run at a review served by s.
func (p *page) stopsAt(stage execrun.Stage, s *stop, token string) {
	r, err := p.store.Load(p.id)
	if err != nil {
		p.t.Fatal(err)
	}
	r.Stage, r.ReviewLink, r.ReviewStore = stage, s.srv.URL+"/?token="+token, p.t.TempDir()
	if err := p.store.Save(r); err != nil {
		p.t.Fatal(err)
	}
}

func (p *page) do(method, path, origin string) (int, string, string) {
	if origin == "" {
		return p.doWith(method, path, nil)
	}
	return p.doWith(method, path, map[string]string{"Origin": origin})
}

func (p *page) doWith(method, path string, headers map[string]string) (int, string, string) {
	req, _ := http.NewRequest(method, p.url+path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := p.c.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Request.URL.Path, string(body)
}

// One address serves one stop after another, and a page from an earlier stop
// can no longer act: its posts are refused, never forwarded to the new one.
func TestRunPage_AddressSurvivesStops(t *testing.T) {
	p := newPage(t)
	if code, _, body := p.do("GET", "/?token=secret", ""); code != 200 || !strings.Contains(body, "Plan and goal") {
		t.Fatalf("no review yet: %d %s", code, body)
	}
	one, two := newStop(t, "one"), newStop(t, "two")
	p.stopsAt(execrun.StageGoalReview, one, "t1")
	_, oldPath, body := p.do("GET", "/", "")
	if !strings.HasPrefix(oldPath, "/s/") || body != "one /" {
		t.Fatalf("first stop: %s %q", oldPath, body)
	}
	if code, _, _ := p.do("POST", oldPath, p.url); code != 200 || len(one.posts) != 1 || !strings.Contains(one.posts[0], "origin="+one.srv.URL) {
		t.Fatalf("a post on the current page: %d %v", code, one.posts)
	}
	// The run page's referrer policy is the page's only one, whatever the
	// review sends: a form keeps its Origin only under "same-origin".
	res, err := p.c.Get(p.url + oldPath)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if got := res.Header.Values("Referrer-Policy"); len(got) != 1 || got[0] != "same-origin" {
		t.Errorf("the review page's referrer policy: %v", got)
	}
	p.stopsAt(execrun.StageCodeReview, two, "t2")
	if code, _, _ := p.do("POST", oldPath, p.url); code != http.StatusConflict || len(two.posts) != 0 || len(one.posts) != 1 {
		t.Fatalf("a post from the earlier page: %d, forwarded %v", code, two.posts)
	}
	if code, _, _ := p.do("POST", "/", p.url); code != http.StatusConflict || len(two.posts) != 0 {
		t.Fatalf("a post to the bare address: %d %v", code, two.posts)
	}
	if _, path, body := p.do("GET", oldPath, ""); path == oldPath || body != "two /" {
		t.Fatalf("reloading the old page: %s %q", path, body)
	}
}

func TestRunPage_NeedsTheToken(t *testing.T) {
	p := newPage(t)
	one := newStop(t, "one")
	p.stopsAt(execrun.StageGoalReview, one, "t1")
	for _, path := range []string{"/", "/_run/goal", "/?token=wrong"} {
		if code, _, _ := p.do("GET", path, ""); code != http.StatusForbidden {
			t.Errorf("%s without the token: %d", path, code)
		}
	}
	_, path, _ := p.do("GET", "/?token=secret", "")
	for _, origin := range []string{"", "http://evil.example", "null"} {
		if code, _, _ := p.do("POST", path, origin); code != http.StatusForbidden || len(one.posts) != 0 {
			t.Errorf("a post from origin %q: %d %v", origin, code, one.posts)
		}
	}
	// "null" is refused even beside Sec-Fetch-Site, which plain http to a
	// private-network name never carries: the pages' "same-origin" referrer policy
	// keeps the real Origin on their own form posts.
	if code, _, _ := p.doWith("POST", path, map[string]string{"Origin": "null", "Sec-Fetch-Site": "same-origin"}); code != http.StatusForbidden || len(one.posts) != 0 {
		t.Errorf("a null-origin post: %d %v", code, one.posts)
	}
	if code, _, _ := p.doWith("GET", "/_run/", nil); code != 200 {
		t.Fatalf("the timeline: %d", code)
	}
	u, _ := url.Parse(p.url)
	if got := p.c.Jar.Cookies(u); len(got) != 1 {
		t.Errorf("cookies = %v", got)
	}
	if _, err := os.Stat(p.store.Dir(p.id)); err != nil {
		t.Fatal(err)
	}
}

// A run with no host says it waits for someone to merge; a run that ended
// with no pull request does not claim one is open.
func TestRunPage_NoHost(t *testing.T) {
	p := newPage(t)
	r, err := p.store.Load(p.id)
	if err != nil {
		t.Fatal(err)
	}
	r.Stage, r.BaseBranch = execrun.StageWatch, "main"
	if err := p.store.Save(r); err != nil {
		t.Fatal(err)
	}
	if _, _, body := p.do("GET", "/?token=secret", ""); !strings.Contains(body, "No host") || !strings.Contains(body, "on main") {
		t.Errorf("watching with no host:\n%s", body)
	}
	r.Stage = execrun.StageDone
	if err := p.store.Save(r); err != nil {
		t.Fatal(err)
	}
	if _, _, body := p.do("GET", "/", ""); !strings.Contains(body, "The change is sent.") || strings.Contains(body, "pull request is open") {
		t.Errorf("done with no pull request:\n%s", body)
	}
}

// Once the reviewer approves a review, its step is done and the next one is
// working, though the run saves the next stage only after the push and the
// pull request. A review still open is the step waiting for the reviewer.
func TestRunPage_ApprovedReviewMovesOn(t *testing.T) {
	p := newPage(t)
	r, err := p.store.Load(p.id)
	if err != nil {
		t.Fatal(err)
	}
	r.Stage, r.ReviewStore = execrun.StagePushReview, t.TempDir()
	if err := p.store.Save(r); err != nil {
		t.Fatal(err)
	}
	now := func() string {
		_, _, body := p.do("GET", "/_run/", "")
		_, rest, _ := strings.Cut(body, `<li class="now">`)
		name, _, _ := strings.Cut(strings.TrimPrefix(rest, `<span class="m">●</span><div class="h"><b>`), "<")
		return name
	}
	p.do("GET", "/?token=secret", "")
	if got := now(); got != "Last review" {
		t.Errorf("before the approval the current step is %q", got)
	}
	events := `{"event":"ready","seq":0}` + "\n" + `{"event":"end","seq":1,"approved":true}` + "\n"
	if err := os.WriteFile(filepath.Join(r.ReviewStore, "events.jsonl"), []byte(events), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := now(); got != "Pull request" {
		t.Errorf("after the approval the current step is %q", got)
	}
}

// On the pull request the run waits on comments, then fixes them: the step
// says which, so it does not read as stuck opening the pull request.
func TestRunPage_PullRequestSaysWhatItDoes(t *testing.T) {
	p := newPage(t)
	r, err := p.store.Load(p.id)
	if err != nil {
		t.Fatal(err)
	}
	p.do("GET", "/?token=secret", "")
	for stage, want := range map[execrun.Stage]string{execrun.StageWatch: "waiting for comments", execrun.StageFix: "fixing comments"} {
		r.Stage = stage
		if err := p.store.Save(r); err != nil {
			t.Fatal(err)
		}
		_, _, body := p.do("GET", "/_run/", "")
		_, rest, _ := strings.Cut(body, `<li class="now">`)
		step, _, _ := strings.Cut(rest, "</li>")
		if !strings.Contains(step, "Pull request") || !strings.Contains(step, want) || strings.Contains(step, "working") {
			t.Errorf("at %s the current step reads:\n%s", stage, step)
		}
	}
}

// The checks run again after the code review is approved, before the commit:
// the page shows the run past the review, not back at Checks.
func TestRunPage_ChecksAfterApprovalAreTheCommit(t *testing.T) {
	p := newPage(t)
	r, err := p.store.Load(p.id)
	if err != nil {
		t.Fatal(err)
	}
	p.do("GET", "/?token=secret", "")
	current := func() string {
		_, _, body := p.do("GET", "/_run/", "")
		_, rest, _ := strings.Cut(body, `<li class="now">`)
		step, _, _ := strings.Cut(rest, "</li>")
		return step
	}
	r.Stage = execrun.StageCheck
	if err := p.store.Save(r); err != nil {
		t.Fatal(err)
	}
	if step := current(); !strings.Contains(step, "Checks") || !strings.Contains(step, "working") {
		t.Errorf("the first checks read:\n%s", step)
	}
	r.CodeApproved = "tree"
	if err := p.store.Save(r); err != nil {
		t.Fatal(err)
	}
	if step := current(); !strings.Contains(step, "Commit") || !strings.Contains(step, "running the checks") {
		t.Errorf("the checks after the approval read:\n%s", step)
	}
}

// The stylesheets of a live review come from the review, which may be a newer
// binary than this server; the timeline page uses this server's own.
func TestRunPage_StylesheetsFollowTheReview(t *testing.T) {
	p := newPage(t)
	own := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "own "+r.URL.Path) })
	srv := httptest.NewServer(Server{Store: p.store, ID: p.id, Token: "secret", Files: own})
	t.Cleanup(srv.Close)
	p.url = srv.URL
	p.do("GET", "/?token=secret", "")
	if _, _, body := p.do("GET", "/handcar.css", ""); body != "own /handcar.css" {
		t.Errorf("with no review: %q", body)
	}
	p.stopsAt(execrun.StageCodeReview, newStop(t, "review"), "t1")
	for _, css := range []string{"/handcar.css", "/pico.min.css"} {
		if _, _, body := p.do("GET", css, ""); body != "review "+css {
			t.Errorf("with a live review, %s = %q", css, body)
		}
	}
}

// form posts an answer from the page, with the given Origin ("" for none).
func (p *page) form(origin string, v url.Values) (int, string) {
	code, _, body := p.post("/_run/answer", origin, v)
	return code, body
}

// post sends form v to path, and gives the status, the path it ended on
// after redirects, and the body.
func (p *page) post(path, origin string, v url.Values) (int, string, string) {
	req, _ := http.NewRequest("POST", p.url+path, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	res, err := p.c.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, res.Request.URL.Path, string(body)
}

// A question the run asks on its page: the timeline shows it as a form and
// stops reloading; a sent answer is written for the run, and a post without
// the run's cookie, from another origin, for another question, or with no
// option picked is refused.
func TestRunPage_Answer(t *testing.T) {
	p := newPage(t)
	q := rq.QuestionSet{ID: "exec-paused-1", Steps: []rq.QuestionStep{{ID: "next", Header: "Paused", Prompt: "The run is paused. What should happen?",
		Options: []rq.QuestionOption{{Label: "Carry on"}, {Label: "Abandon the run"}}}}}
	data, _ := json.Marshal(q)
	if err := os.WriteFile(filepath.Join(p.store.Dir(p.id), execrun.QuestionFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := p.store.Load(p.id)
	if err != nil {
		t.Fatal(err)
	}
	r.PausedNote = "## Left to you\n\n- Invert the `trust` field.\n"
	if err := p.store.Save(r); err != nil {
		t.Fatal(err)
	}
	answer := url.Values{"id": {q.ID}, "s:next": {"Carry on"}}

	// No cookie yet: refused.
	if code, _ := p.form(p.url, answer); code != http.StatusForbidden {
		t.Fatalf("a post with no token: %d", code)
	}
	code, _, body := p.do("GET", "/?token=secret", "")
	if code != 200 || !strings.Contains(body, "The run is paused. What should happen?") || !strings.Contains(body, `value="Carry on"`) {
		t.Fatalf("the timeline does not ask: %d %s", code, body)
	}
	if !strings.Contains(body, "<h2") || !strings.Contains(body, "<code>trust</code>") || strings.Index(body, "Left to you") > strings.Index(body, `class="ask"`) {
		t.Errorf("the agent's note is not shown, rendered, above the question:\n%s", body)
	}
	if strings.Contains(body, `http-equiv="refresh"`) || strings.Contains(body, " checked") {
		t.Errorf("a page that asks must not reload itself or pick for the reviewer:\n%s", body)
	}
	for name, origin := range map[string]string{"another origin": "http://elsewhere.example", "no origin": ""} {
		if code, _ := p.form(origin, answer); code != http.StatusForbidden {
			t.Errorf("%s: %d", name, code)
		}
	}
	if code, body := p.form(p.url, url.Values{"id": {q.ID}}); code != http.StatusBadRequest || !strings.Contains(body, "pick an option or type an answer") {
		t.Errorf("an empty answer: %d %s", code, body)
	}
	if code, _ := p.form(p.url, url.Values{"id": {"exec-paused-0"}, "s:next": {"Carry on"}}); code != http.StatusConflict {
		t.Errorf("an answer to another question: %d", code)
	}
	if _, err := os.Stat(filepath.Join(p.store.Dir(p.id), execrun.AnswerFile)); !os.IsNotExist(err) {
		t.Fatalf("a refused post wrote an answer: %v", err)
	}
	if code, body := p.form(p.url, answer); code != 200 || strings.Contains(body, "What should happen?") {
		t.Fatalf("the answer: %d %s", code, body)
	}
	var got execrun.PageAnswer
	data, _ = os.ReadFile(filepath.Join(p.store.Dir(p.id), execrun.AnswerFile))
	if json.Unmarshal(data, &got) != nil || got.ID != q.ID || len(got.Steps["next"].Picked) != 1 || got.Steps["next"].Picked[0] != "Carry on" {
		t.Errorf("the answer written: %s", data)
	}
	// Sent once: the same form again is from an earlier step.
	if code, _ := p.form(p.url, answer); code != http.StatusConflict {
		t.Errorf("a second send: %d", code)
	}
}

// The page is built from the review's parts: the question is the review's
// question card, and the toolbar's two theme buttons change the saved theme
// the page and the reviews share.
func TestRunPage_LooksLikeAReview(t *testing.T) {
	p := newPage(t)
	rec := 0
	q := rq.QuestionSet{ID: "exec-paused-3", Steps: []rq.QuestionStep{{ID: "next", Header: "Paused", Prompt: "What should happen?", Recommended: &rec,
		Options: []rq.QuestionOption{{Label: "Carry on", Detail: "The run goes on."}, {Label: "Abandon the run"}}}}}
	data, _ := json.Marshal(q)
	if err := os.WriteFile(filepath.Join(p.store.Dir(p.id), execrun.QuestionFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, body := p.do("GET", "/?token=secret", "")
	for _, want := range []string{`<header class="bar`, `class="question-card"`, `class="question-option is-recommended"`, `class="question-rec">Recommended`,
		`class="question-option-detail">The run goes on.`, `data-scheme="solarized"`, `title="Color scheme: Solarized. Next: Gruvbox"`, `title="Mode: System. Next: Light"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	if strings.Contains(body, "data-mode=") {
		t.Errorf("System mode sets no data-mode:\n%s", body)
	}
	// Each button moves its setting one step, and comes back to its page.
	for _, c := range []struct{ cycle, back, wantBack, want string }{
		{"scheme", "/_run/plan", "/_run/plan", `data-scheme="gruvbox"`},
		{"mode", "https://elsewhere.example/", "/_run/", `data-mode="light"`},
	} {
		code, at, _ := p.post("/_run/theme", p.url, url.Values{"cycle": {c.cycle}, "back": {c.back}})
		if code != 200 || at != c.wantBack {
			t.Errorf("cycle %s: %d at %q, want the page %q", c.cycle, code, at, c.wantBack)
		}
		if _, _, body := p.do("GET", "/_run/", ""); !strings.Contains(body, c.want) {
			t.Errorf("after cycling the %s the page lacks %s", c.cycle, c.want)
		}
	}
	if code, _, _ := p.post("/_run/theme", p.url, url.Values{"cycle": {"font"}}); code != http.StatusBadRequest {
		t.Errorf("an unknown setting: %d", code)
	}
	if code, _, _ := p.post("/_run/theme", "http://elsewhere.example", url.Values{"cycle": {"mode"}}); code != http.StatusForbidden {
		t.Errorf("a theme change from another origin: %d", code)
	}
}

// Review the code needs no pick: it asks the run to open the question in a
// review of the code, and only for the question the page shows.
func TestRunPage_ReviewTheCode(t *testing.T) {
	p := newPage(t)
	q := rq.QuestionSet{ID: "exec-paused-2", Steps: []rq.QuestionStep{{ID: "next", Header: "Pull request", Prompt: "Paused on #597.",
		Options: []rq.QuestionOption{{Label: "Merge now"}, {Label: "Abandon the run"}}}}}
	data, _ := json.Marshal(q)
	if err := os.WriteFile(filepath.Join(p.store.Dir(p.id), execrun.QuestionFile), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, body := p.do("GET", "/?token=secret", ""); !strings.Contains(body, `name="review"`) || !strings.Contains(body, "Review the code") {
		t.Fatalf("no Review the code button:\n%s", body)
	}
	if code, _ := p.form(p.url, url.Values{"id": {"exec-paused-0"}, "review": {"1"}}); code != http.StatusConflict {
		t.Errorf("a review asked from another question: %d", code)
	}
	if code, body := p.form(p.url, url.Values{"id": {q.ID}, "review": {"1"}}); code != 200 || strings.Contains(body, "Paused on #597.") {
		t.Fatalf("review the code: %d %s", code, body)
	}
	var got execrun.PageAnswer
	data, _ = os.ReadFile(filepath.Join(p.store.Dir(p.id), execrun.AnswerFile))
	if json.Unmarshal(data, &got) != nil || got.ID != q.ID || !got.Review || len(got.Steps) != 0 {
		t.Errorf("the request written: %s", data)
	}
}

// Each step shows when it last started, and the times read in order down the
// page: a step the run went back before shows no time until it runs again,
// the checks after an approved code review are the commit's, and a time from
// another day carries its date.
func TestStepTimes_ReadInOrder(t *testing.T) {
	day := time.Date(2026, 12, 12, 0, 0, 0, 0, time.Local)
	at := func(h, m int) time.Time { return day.Add(time.Duration(h)*time.Hour + time.Duration(m)*time.Minute) }
	var tl []execrun.Entry
	for _, e := range []struct {
		stage execrun.Stage
		at    time.Time
	}{
		{execrun.StagePlanReview, at(-2, 0)}, // the day before, 22:00
		{execrun.StageBuild, at(18, 0)}, {execrun.StageCheck, at(18, 30)}, {execrun.StageCodeReview, at(18, 40)},
		{execrun.StageCheck, at(19, 0)}, {execrun.StageCommit, at(19, 5)}, {execrun.StagePushReview, at(19, 10)},
		{execrun.StageWatch, at(19, 20)}, {execrun.StagePaused, at(19, 30)},
		{execrun.StageBuild, at(20, 0)}, {execrun.StageCheck, at(20, 10)}, {execrun.StageCodeReview, at(20, 20)},
		{execrun.StageCheck, at(20, 30)},
	} {
		tl = append(tl, execrun.Entry{At: e.at, Stage: e.stage})
	}
	var got []string
	for _, ts := range stepTimes(tl) {
		s := ""
		if !ts.IsZero() {
			s = clock(ts, at(21, 0))
		}
		got = append(got, s)
	}
	want := []string{"Dec 11 22:00", "20:00", "20:10", "20:20", "20:30", "", "", ""}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("step times\n got %q\nwant %q", got, want)
	}
}

// A detached run's page says the work goes on by hand, not that it is working.
func TestRunPage_Detached(t *testing.T) {
	p := newPage(t)
	r, err := p.store.Load(p.id)
	if err != nil {
		t.Fatal(err)
	}
	r.Stage = execrun.StageDetached
	if err := p.store.Save(r); err != nil {
		t.Fatal(err)
	}
	p.do("GET", "/?token=secret", "")
	_, _, body := p.do("GET", "/_run/", "")
	_, rest, _ := strings.Cut(body, `<li class="now">`)
	step, _, _ := strings.Cut(rest, "</li>")
	if !strings.Contains(step, "detached") || strings.Contains(step, "working") {
		t.Errorf("a detached run's current step reads:\n%s", step)
	}
}
